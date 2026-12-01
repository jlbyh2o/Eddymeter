package health

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// querySettings bound every health query. The checks are meant to take well
// under a second; the limits only stop a runaway query.
var querySettings = clickhouse.Settings{
	"max_execution_time":     20,
	"max_memory_usage":       uint64(1 << 30),
	"max_rows_to_group_by":   uint64(5_000_000),
	"group_by_overflow_mode": "throw",
	"readonly":               2,
}

func queryContext(ctx context.Context, params map[string]string) context.Context {
	return clickhouse.Context(ctx, clickhouse.WithParameters(params), clickhouse.WithSettings(querySettings))
}

func idList(ids []uint32) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatUint(uint64(id), 10)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func chTime(t time.Time) string { return strconv.FormatInt(t.Unix(), 10) }

// Query results are capped; a site with more devices or interface pairs
// gets partial checks rather than an unbounded result.
const (
	maxTrafficRows  = 100_000
	maxSamplingRows = 10_000
	maxPairRows     = 10_000
)

// trafficQuery sums each device's traffic per interface pair from the
// hourly rollup, from the start of since's hour: the last one to two hours.
var trafficQuery = `
SELECT device_id, in_if, out_if, sum(bytes) AS b
FROM flows_hourly
WHERE hour >= toStartOfHour({since:DateTime}) AND device_id IN {devices:Array(UInt32)}
GROUP BY device_id, in_if, out_if
ORDER BY device_id, in_if, out_if
LIMIT ` + strconv.Itoa(maxTrafficRows)

// conversationKey identifies a conversation as seen from its LAN side: the
// source, and the destination after NAT when the exporter reports one. A
// router's inbound record (destination: its public address; post-NAT
// destination: the internal host) and a switch's record of the same packets
// (destination: the internal host) get the same key.
const conversationKey = `cityHash64(src_addr, if(nat_dst_addr = toIPv6('::'), dst_addr, nat_dst_addr), src_port,
	if(nat_dst_addr = toIPv6('::'), dst_port, nat_dst_port), protocol)`

// duplicateQuery samples conversations of the last hour by key and counts,
// per device, the sampled conversations (other = 0), those another device
// also reported in the same minute (per other device), and those the
// device itself reported twice (twice, on the other = 0 row).
//
// Each inner row is one sampled conversation in one minute: the devices
// that reported it, and which of them reported it twice. A device reported
// a conversation twice when its records of it name more than one
// interface pair, or when two of its unsampled records are the same: same
// interfaces, same start second, same bytes. That is the mark of a device
// that exports a flow both where it enters and where it leaves. A flow
// split by the exporter's timeouts gives records with different start
// times, and sampled records (sFlow) are single packets, so equal ones
// prove nothing.
var duplicateQuery = `
SELECT pair.1 AS device, pair.2 AS other, count() AS n,
       countIf(other = 0 AND has(twice, device)) AS twice_count
FROM (
    SELECT groupUniqArray(device_id) AS devs,
           arrayFilter((d, t) -> t, groupArray(device_id), groupArray(dup)) AS twice
    FROM (
        SELECT toStartOfMinute(time_received) AS minute, ` + conversationKey + ` AS conv, device_id,
               uniqExact(in_if, out_if) > 1
                   OR uniqExactIf((in_if, out_if, toStartOfSecond(flow_start), bytes), sampling_rate <= 1)
                      < countIf(sampling_rate <= 1) AS dup
        FROM flows
        WHERE time_received >= {since:DateTime} AND device_id IN {devices:Array(UInt32)}
          AND ` + conversationKey + ` % ` + strconv.Itoa(sampleModulus) + ` = 0
        GROUP BY minute, conv, device_id
    )
    GROUP BY minute, conv
)
ARRAY JOIN arrayConcat(
    arrayMap(d -> (d, toUInt32(0)), devs),
    arrayFlatten(arrayMap(d -> arrayMap(o -> (d, o), arrayFilter(o -> o != d, devs)), devs))
) AS pair
GROUP BY device, other
ORDER BY device, other
LIMIT ` + strconv.Itoa(maxPairRows)

// samplingQuery lists the sampling rates each device's records used in the
// last day.
var samplingQuery = `
SELECT device_id, sampling_rate, count(), min(time_received), max(time_received)
FROM flows
WHERE time_received >= {since:DateTime} AND device_id IN {devices:Array(UInt32)}
GROUP BY device_id, sampling_rate
ORDER BY device_id, max(time_received) DESC, sampling_rate
LIMIT ` + strconv.Itoa(maxSamplingRows)

// flowRateQuery counts one device's records per 5-minute bucket.
const flowRateQuery = `
SELECT toStartOfFiveMinutes(time_received) AS t, count()
FROM flows
WHERE device_id = {device:UInt32} AND time_received >= {since:DateTime}
GROUP BY t
ORDER BY t
LIMIT 1000`

// readChecks runs the traffic checks for the devices in ids.
func readChecks(ctx context.Context, conn driver.Conn, ids []uint32, now time.Time) (map[uint32]*deviceData, error) {
	out := make(map[uint32]*deviceData, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	data := func(id uint32) *deviceData {
		d := out[id]
		if d == nil {
			d = &deviceData{}
			out[id] = d
		}
		return d
	}
	devs := idList(ids)
	since := now.Add(-HintWindow)

	rows, err := conn.Query(queryContext(ctx, map[string]string{"since": chTime(since), "devices": devs}), trafficQuery)
	if err != nil {
		return nil, fmt.Errorf("read interface traffic: %w", err)
	}
	for rows.Next() {
		var id uint32
		var p pairTraffic
		if err := rows.Scan(&id, &p.inIf, &p.outIf, &p.bytes); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("read interface traffic: %w", err)
		}
		d := data(id)
		d.traffic = append(d.traffic, p)
	}
	if err := closeRows(rows); err != nil {
		return nil, fmt.Errorf("read interface traffic: %w", err)
	}

	rows, err = conn.Query(queryContext(ctx, map[string]string{"since": chTime(since), "devices": devs}), duplicateQuery)
	if err != nil {
		return nil, fmt.Errorf("look for duplicate records: %w", err)
	}
	for rows.Next() {
		var id, other uint32
		var n, twice uint64
		if err := rows.Scan(&id, &other, &n, &twice); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("look for duplicate records: %w", err)
		}
		d := data(id)
		if other == 0 {
			d.duplicates.sampled = n
			d.duplicates.twice = twice
			continue
		}
		if d.duplicates.shared == nil {
			d.duplicates.shared = map[uint32]uint64{}
		}
		d.duplicates.shared[other] = n
	}
	if err := closeRows(rows); err != nil {
		return nil, fmt.Errorf("look for duplicate records: %w", err)
	}

	rows, err = conn.Query(queryContext(ctx, map[string]string{"since": chTime(now.Add(-SamplingWindow)), "devices": devs}), samplingQuery)
	if err != nil {
		return nil, fmt.Errorf("read sampling rates: %w", err)
	}
	for rows.Next() {
		var id uint32
		var r SamplingRate
		if err := rows.Scan(&id, &r.Rate, &r.Records, &r.FirstSeen, &r.LastSeen); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("read sampling rates: %w", err)
		}
		r.FirstSeen, r.LastSeen = r.FirstSeen.UTC(), r.LastSeen.UTC()
		d := data(id)
		d.sampling = append(d.sampling, r)
	}
	if err := closeRows(rows); err != nil {
		return nil, fmt.Errorf("read sampling rates: %w", err)
	}
	return out, nil
}

// bucket is the flow-rate history's bucket size.
const bucket = 5 * time.Minute

// readFlowRate returns a device's flow rate over the last day, with empty
// buckets filled in.
func readFlowRate(ctx context.Context, conn driver.Conn, id uint32, now time.Time) ([]RatePoint, error) {
	start := now.Add(-SamplingWindow).Truncate(bucket).Add(bucket)
	rows, err := conn.Query(queryContext(ctx, map[string]string{
		"device": strconv.FormatUint(uint64(id), 10), "since": chTime(start),
	}), flowRateQuery)
	if err != nil {
		return nil, fmt.Errorf("read flow rate: %w", err)
	}
	counts := map[int64]uint64{}
	for rows.Next() {
		var t time.Time
		var n uint64
		if err := rows.Scan(&t, &n); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("read flow rate: %w", err)
		}
		counts[t.Unix()] = n
	}
	if err := closeRows(rows); err != nil {
		return nil, fmt.Errorf("read flow rate: %w", err)
	}

	var out []RatePoint
	for t := start; !t.After(now); t = t.Add(bucket) {
		// The current bucket is only partly over.
		seconds := min(bucket, now.Sub(t)).Seconds()
		rate := 0.0
		if n := counts[t.Unix()]; n > 0 && seconds > 0 {
			rate = float64(n) / max(seconds, 1)
		}
		out = append(out, RatePoint{Time: t.UTC(), FlowsPerSecond: rate})
	}
	return out, nil
}

func closeRows(rows driver.Rows) error {
	err := rows.Err()
	if cerr := rows.Close(); err == nil {
		err = cerr
	}
	return err
}
