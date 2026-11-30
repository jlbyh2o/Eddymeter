-- +goose NO TRANSACTION
-- +goose Up
-- Hourly rollup of the flows table, for reports over long or old time
-- ranges. A materialized view adds every batch inserted into flows to it, so
-- it is always as current as the raw records.
--
-- What it keeps: the hour, and every column reports group or filter on
-- except those that would multiply the row count without answering "who
-- talked to whom": the client-side ports (src_port, dst_port, and the NAT
-- ports; service_port keeps the service side), TCP flags, MAC addresses,
-- per-flow timing, the sampling rate, and the exporter address and
-- observation domain. The post-NAT addresses stay, because the internal host
-- of inbound traffic is the post-NAT destination. Derived fields (direction,
-- interface roles, internal and remote host, subnet labels, IP version) are
-- computed from these columns at query time exactly as on raw records, and
-- the columns have the same names and types as in flows so the same SQL
-- works on both tables.
--
-- Layout:
--
-- * SummingMergeTree sums bytes, packets, and flows (the number of raw
--   records) of rows with the same sorting key when parts merge. Rows are
--   only summed eventually, so queries must always use sum() and never read
--   a row as a complete hour.
-- * The sorting key is every kept dimension; the primary index uses only
--   its (device, hour, interfaces) prefix, like the flows table, so it stays
--   small.
-- * PARTITION BY month. Hourly data is kept for a year or more, and monthly
--   partitions keep the partition count low. With ttl_only_drop_parts, a
--   month is dropped as a whole once its last hour is past retention, so
--   up to a month more than the retention can stay on disk; reports never
--   read past the retention.
-- * non_replicated_deduplication_window: when the batch writer retries an
--   insert into flows with the same insert_deduplication_token, ClickHouse
--   skips the duplicate block in flows but still pushes it through the
--   view, with a token derived from the original one. Without a
--   deduplication window here, the rollup would count the retried batch
--   twice.
-- * The TTL starts at 365 days; Flowalyzer changes it at startup and when
--   the hourly retention setting changes (ALTER TABLE flows_hourly MODIFY
--   TTL).
CREATE TABLE IF NOT EXISTS flows_hourly
(
    hour         DateTime('UTC') CODEC(Delta, ZSTD(1)),

    device_id    UInt32,
    in_if        UInt32,
    out_if       UInt32,

    src_addr     IPv6 CODEC(ZSTD(1)),
    dst_addr     IPv6 CODEC(ZSTD(1)),
    nat_src_addr IPv6 CODEC(ZSTD(1)),
    nat_dst_addr IPv6 CODEC(ZSTD(1)),
    service_port UInt16 CODEC(ZSTD(1)),
    protocol     UInt8 CODEC(ZSTD(1)),

    src_as       UInt32 CODEC(ZSTD(1)),
    dst_as       UInt32 CODEC(ZSTD(1)),
    src_country  LowCardinality(String),
    dst_country  LowCardinality(String),
    src_vlan     UInt16 CODEC(ZSTD(1)),
    dst_vlan     UInt16 CODEC(ZSTD(1)),

    bytes        UInt64 CODEC(T64, ZSTD(1)),
    packets      UInt64 CODEC(T64, ZSTD(1)),
    -- The number of raw flow records summed into the row.
    flows        UInt64 CODEC(T64, ZSTD(1))
)
ENGINE = SummingMergeTree((bytes, packets, flows))
PARTITION BY toYYYYMM(hour)
PRIMARY KEY (device_id, hour, in_if, out_if)
ORDER BY (device_id, hour, in_if, out_if, src_addr, dst_addr, nat_src_addr, nat_dst_addr,
          service_port, protocol, src_as, dst_as, src_country, dst_country, src_vlan, dst_vlan)
TTL hour + INTERVAL 365 DAY
SETTINGS
    ttl_only_drop_parts = 1,
    materialize_ttl_recalculate_only = 1,
    non_replicated_deduplication_window = 1000;

CREATE MATERIALIZED VIEW IF NOT EXISTS flows_hourly_mv TO flows_hourly AS
SELECT
    toStartOfHour(time_received) AS hour,
    device_id, in_if, out_if,
    src_addr, dst_addr, nat_src_addr, nat_dst_addr, service_port, protocol,
    src_as, dst_as, src_country, dst_country, src_vlan, dst_vlan,
    sum(flows.bytes) AS bytes,
    sum(flows.packets) AS packets,
    count() AS flows
FROM flows
GROUP BY hour, device_id, in_if, out_if,
    src_addr, dst_addr, nat_src_addr, nat_dst_addr, service_port, protocol,
    src_as, dst_as, src_country, dst_country, src_vlan, dst_vlan;

-- Backfill: add the flow records stored before the view existed.
--
-- Migrations run at startup before flow collection starts, so nothing is
-- inserted into flows while this runs, and every row the rollup can hold so
-- far comes from a row that is still in flows. Emptying the rollup first and
-- then copying all of flows therefore gives the same result however often
-- it runs: if the migration is interrupted after the copy and runs again,
-- the rollup is rebuilt rather than counted twice.
--
-- An earlier run that was interrupted on the Flowalyzer side (a restart
-- during a long copy) can still be running in ClickHouse, which would add
-- its rows after the TRUNCATE below. Stop it first and wait until it has
-- stopped.
--
-- Rows are copied one per raw record, not grouped, so memory use doesn't
-- grow with the amount of history; each inserted block is summed on insert,
-- and SummingMergeTree sums the rest as parts merge.
KILL QUERY
WHERE current_database = currentDatabase()
  AND positionCaseInsensitive(query, 'INSERT INTO flows_hourly') > 0
SYNC
SETTINGS kill_throw_if_noop = 0;

TRUNCATE TABLE IF EXISTS flows_hourly;

INSERT INTO flows_hourly
    (hour, device_id, in_if, out_if,
     src_addr, dst_addr, nat_src_addr, nat_dst_addr, service_port, protocol,
     src_as, dst_as, src_country, dst_country, src_vlan, dst_vlan,
     bytes, packets, flows)
SELECT
    toStartOfHour(time_received) AS hour,
    device_id, in_if, out_if,
    src_addr, dst_addr, nat_src_addr, nat_dst_addr, service_port, protocol,
    src_as, dst_as, src_country, dst_country, src_vlan, dst_vlan,
    bytes, packets, toUInt64(1) AS flows
FROM flows
-- Deduplication is for retried batches; here it could drop a copied block
-- that happens to equal an earlier one.
SETTINGS insert_deduplicate = 0;

-- +goose Down
DROP VIEW IF EXISTS flows_hourly_mv;
DROP TABLE IF EXISTS flows_hourly;
