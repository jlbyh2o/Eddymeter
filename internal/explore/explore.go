// Package explore runs the Explore page's reports: traffic over time and a
// top-N table for a time range, a filter, and group-by dimensions, read from
// ClickHouse.
//
// Each report reads either the raw flows table or its hourly rollup
// (flows_hourly), chosen per request; see Resolution. The two tables have
// the same column names, so the filter and group-by SQL is the same for
// both.
//
// Filters and group-by expressions come from the query package, so user
// input reaches SQL only as typed query parameters. Every query runs with
// limits on time, memory, and the number of groups, and their errors are
// reported in plain words.
//
// Traffic direction (outbound, inbound, internal, router, transit, ignored,
// unknown) is derived from interface roles at query time. By default,
// records on interfaces an admin marked "ignore" are left out, so each
// conversation is counted once; Request.IncludeIgnored counts every record.
package explore

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/jlbyh2o/Flowalyzer/internal/query"
	"github.com/jlbyh2o/Flowalyzer/internal/refdata/iana"
)

// Metric is what a report measures.
type Metric string

// Metrics.
const (
	MetricBPS     Metric = "bps"     // bits per second
	MetricBytes   Metric = "bytes"   // bytes
	MetricPackets Metric = "packets" // packets
	MetricFlows   Metric = "flows"   // flow records
)

// Valid reports whether m is a known metric.
func (m Metric) Valid() bool {
	switch m {
	case MetricBPS, MetricBytes, MetricPackets, MetricFlows:
		return true
	}
	return false
}

// Resolution is the data a report reads.
type Resolution string

// Resolutions.
const (
	// ResolutionRaw reads individual flow records (the flows table).
	ResolutionRaw Resolution = "raw"
	// ResolutionHourly reads hourly totals (the flows_hourly rollup). A
	// report reads them when its range is longer than RollupAfter or
	// starts before the oldest raw record kept, and every field it filters
	// or groups by is in the rollup (query.Field.Rollup). Its range is
	// widened to whole hours and its buckets are at least an hour.
	ResolutionHourly Resolution = "hourly"
)

// RollupAfter is the longest time range read from raw flow records when
// the hourly rollup could answer it.
const RollupAfter = 48 * time.Hour

// Request limits.
const (
	DefaultLimit = 10
	MaxLimit     = 50
	MaxGroupBy   = 4
	// MinStep is the smallest bucket of the time series. Exporters send
	// long flows in one-minute pieces at best, so smaller buckets would
	// only show those pieces as spikes.
	MinStep = time.Minute
	// TargetPoints is the most points a time series has.
	TargetPoints = 300
)

// steps are the bucket sizes of the time series, smallest first.
var steps = []time.Duration{
	time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute,
	time.Hour, 2 * time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour,
	24 * time.Hour, 48 * time.Hour, 7 * 24 * time.Hour,
}

// StepFor returns the bucket size for a time range: the smallest step that
// gives at most TargetPoints buckets.
func StepFor(d time.Duration) time.Duration {
	for _, s := range steps {
		if d <= s*TargetPoints {
			return s
		}
	}
	return steps[len(steps)-1]
}

// Limits bound the cost of one report query.
type Limits struct {
	// MaxExecutionTime is ClickHouse's max_execution_time.
	MaxExecutionTime time.Duration
	// MaxMemoryUsage is ClickHouse's max_memory_usage, in bytes.
	MaxMemoryUsage uint64
	// MaxRowsToGroupBy is ClickHouse's max_rows_to_group_by: the most
	// distinct groups a query may build.
	MaxRowsToGroupBy uint64
}

// DefaultLimits are the limits used when Options.Limits is zero.
var DefaultLimits = Limits{
	MaxExecutionTime: 30 * time.Second,
	MaxMemoryUsage:   2 << 30,
	MaxRowsToGroupBy: 2_000_000,
}

// Options configure a Service.
type Options struct {
	// Conn is the ClickHouse connection. Its database holds the flows table
	// and the name dictionaries (see query.Dict*).
	Conn driver.Conn
	// Engine compiles filters.
	Engine *query.Engine
	// Sources resolve group values to names; usually the Engine's sources.
	Sources query.Sources
	// IANA returns the current IANA registry, for service and protocol
	// names. Nil means the embedded copy.
	IANA func() *iana.Registry
	// RetentionDays returns how many days raw flow records are kept. A
	// report on raw records can't start earlier than that. Nil means 30.
	RetentionDays func(ctx context.Context) (int, error)
	// HourlyRetentionDays returns how many days the hourly rollup is kept.
	// No report can start earlier than that. Nil means 365.
	HourlyRetentionDays func(ctx context.Context) (int, error)
	// Table is the flows table; "" means "flows".
	Table string
	// HourlyTable is the hourly rollup; "" means "flows_hourly".
	HourlyTable string
	// Limits bound each query; zero fields use DefaultLimits.
	Limits Limits
	// ExportLimits bound each raw record query (see Records); zero fields
	// use DefaultExportLimits. MaxRowsToGroupBy is not used.
	ExportLimits Limits
	// Now returns the current time; nil means time.Now.
	Now func() time.Time
}

// Service runs reports. It is safe for concurrent use.
type Service struct {
	opts Options

	mu          sync.Mutex
	dicts       map[string]bool
	dictsLoaded time.Time
}

// New returns a Service.
func New(opts Options) *Service {
	if opts.Table == "" {
		opts.Table = "flows"
	}
	if opts.HourlyTable == "" {
		opts.HourlyTable = "flows_hourly"
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Limits.MaxExecutionTime == 0 {
		opts.Limits.MaxExecutionTime = DefaultLimits.MaxExecutionTime
	}
	if opts.Limits.MaxMemoryUsage == 0 {
		opts.Limits.MaxMemoryUsage = DefaultLimits.MaxMemoryUsage
	}
	if opts.Limits.MaxRowsToGroupBy == 0 {
		opts.Limits.MaxRowsToGroupBy = DefaultLimits.MaxRowsToGroupBy
	}
	if opts.ExportLimits.MaxExecutionTime == 0 {
		opts.ExportLimits.MaxExecutionTime = DefaultExportLimits.MaxExecutionTime
	}
	if opts.ExportLimits.MaxMemoryUsage == 0 {
		opts.ExportLimits.MaxMemoryUsage = DefaultExportLimits.MaxMemoryUsage
	}
	return &Service{opts: opts}
}

// Request is a report request.
type Request struct {
	// From and To are the time range, To exclusive.
	From, To time.Time
	// Filter selects flow records; nil matches all.
	Filter *query.Filter
	// GroupBy lists group-by fields (catalog names with GroupBy set). With
	// none, the report has one row: the total.
	GroupBy []string
	// Metric is what to measure; "" means bits per second.
	Metric Metric
	// Limit is the number of top groups; 0 means DefaultLimit.
	Limit int
	// IncludeIgnored counts records on interfaces whose role is "ignore".
	IncludeIgnored bool
}

// Dimension is a group-by field.
type Dimension struct {
	Field string `json:"field"`
	Label string `json:"label"`
}

// Row is one row of a report: a group (or "Other", or the total) with its
// totals and time series.
type Row struct {
	// Values has one entry per group-by dimension; it is empty for the
	// total and for Other.
	Values []GroupValue `json:"values"`
	// Other is true for the row that sums every group outside the top N.
	Other   bool   `json:"other,omitempty"`
	Bytes   uint64 `json:"bytes"`
	Packets uint64 `json:"packets"`
	Flows   uint64 `json:"flows"`
	// Value is the metric over the whole range (for bits per second, the
	// average rate).
	Value float64 `json:"value"`
	// Percent is Value as a percentage of the total.
	Percent float64 `json:"percent"`
	// Series is the metric per time bucket, aligned with Result.Times.
	Series []float64 `json:"series"`
}

// Notice is something the user should know about a report.
type Notice struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Notice codes.
const (
	NoticeRangeClamped     = "range_clamped"
	NoticeRolesUnavailable = "roles_unavailable"
	NoticeNamesUnavailable = "names_unavailable"
	NoticeUnknownRoles     = "unknown_roles"
	NoticeFilter           = "filter"
)

// DeviceRef names a device.
type DeviceRef struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
}

// Result is a report.
type Result struct {
	From   time.Time `json:"from"`
	To     time.Time `json:"to"`
	Step   int64     `json:"step"` // seconds
	Metric Metric    `json:"metric"`
	// Resolution is the data the report read: raw records or hourly totals.
	Resolution Resolution `json:"resolution"`
	// GroupBy are the dimensions of each row's Values.
	GroupBy []Dimension `json:"group_by"`
	// Times are the bucket starts, in Unix milliseconds.
	Times []int64 `json:"times"`
	// Rows are the top groups by the metric, largest first.
	Rows []Row `json:"rows"`
	// Other sums every group outside Rows; nil if there are none.
	Other *Row `json:"other,omitempty"`
	// Total sums every record in the report.
	Total Row `json:"total"`
	// IncludeIgnored echoes the request.
	IncludeIgnored bool `json:"include_ignored"`
	// UnknownDevices are devices with traffic on interfaces that have no
	// role, so direction is "unknown" and totals may be wrong.
	UnknownDevices []DeviceRef `json:"unknown_devices"`
	Notices        []Notice    `json:"notices"`
}

// Errors.
var (
	// ErrNamesUnavailable means a field needs a name dictionary that
	// doesn't exist in ClickHouse yet.
	ErrNamesUnavailable = errors.New("this report needs interface roles or subnet labels, which aren't available in ClickHouse yet")
	// ErrTimeout, ErrTooMuchMemory, and ErrTooManyGroups mean the query
	// hit a limit.
	ErrTimeout       = errors.New("the report took too long; narrow the time range or the filter")
	ErrTooMuchMemory = errors.New("the report needs too much memory; narrow the time range or the filter, or group by fewer dimensions")
	ErrTooManyGroups = errors.New("the report has too many groups; narrow the time range or the filter, or group by fewer dimensions")
)

// RequestError is a problem with a request, such as an invalid time range.
type RequestError struct{ Message string }

func (e *RequestError) Error() string { return e.Message }

func badRequest(format string, args ...any) error {
	return &RequestError{Message: fmt.Sprintf(format, args...)}
}

// dictionary-existence results are cached this long.
const dictCacheTTL = 10 * time.Second

// dictionaries returns the dictionaries in the connection's database.
func (s *Service) dictionaries(ctx context.Context) (map[string]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.opts.Now()
	if s.dicts == nil || now.Sub(s.dictsLoaded) > dictCacheTTL {
		rows, err := s.opts.Conn.Query(ctx, "SELECT name FROM system.dictionaries WHERE database = currentDatabase()")
		if err != nil {
			return nil, fmt.Errorf("list dictionaries: %w", err)
		}
		defer rows.Close()
		dicts := map[string]bool{}
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				return nil, err
			}
			dicts[n] = true
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		s.dicts, s.dictsLoaded = dicts, now
	}
	return s.dicts, nil
}

// plan is a validated request, ready to run.
type plan struct {
	from, to time.Time
	step     time.Duration
	// resolution, table, and timeCol say which table the plan reads and
	// its time column.
	resolution Resolution
	table      string
	timeCol    string
	dims       []query.Field
	exprs      []string
	where      string
	params     map[string]string
	roles      bool // the interface dictionary exists
	notices    []Notice
	limit      int
	metric     Metric
	direct     string // the direction expression
	// directOut is the direction expression that works without the
	// interface dictionary, for output columns.
	directOut string
	settings  clickhouse.Settings
}

// Run runs a report.
func (s *Service) Run(ctx context.Context, req Request) (*Result, error) {
	p, err := s.plan(ctx, req, false)
	if err != nil {
		return nil, err
	}
	res := &Result{
		From: p.from, To: p.to, Step: int64(p.step / time.Second), Metric: p.metric, Resolution: p.resolution,
		GroupBy: make([]Dimension, len(p.dims)), Rows: []Row{}, UnknownDevices: []DeviceRef{},
		IncludeIgnored: req.IncludeIgnored, Notices: append([]Notice{}, p.notices...), Times: []int64{},
	}
	for i, d := range p.dims {
		res.GroupBy[i] = Dimension{Field: d.Name, Label: d.Label}
	}
	// Buckets start at multiples of the step since the Unix epoch, as
	// ClickHouse's toStartOfInterval does.
	stepSec := int64(p.step / time.Second)
	start := time.Unix(p.from.Unix()-p.from.Unix()%stepSec, 0).UTC()
	for t := start; t.Before(p.to); t = t.Add(p.step) {
		res.Times = append(res.Times, t.UnixMilli())
	}

	ctx = clickhouse.Context(ctx, clickhouse.WithParameters(p.params), clickhouse.WithSettings(p.settings))
	total, unknownDevs, err := s.totals(ctx, p)
	if err != nil {
		return nil, err
	}
	res.Total = total
	names := newNamer(ctx, s.opts.Sources, s.opts.IANA)
	for _, id := range unknownDevs {
		ref := DeviceRef{ID: id, Name: fmt.Sprintf("Device #%d", id)}
		if d, ok := names.device(id); ok {
			ref.Name = d.Name
		}
		res.UnknownDevices = append(res.UnknownDevices, ref)
	}
	if len(res.UnknownDevices) > 0 {
		res.Notices = append(res.Notices, Notice{Code: NoticeUnknownRoles,
			Message: "Some traffic is on interfaces without a role, so its direction is unknown. Totals may be wrong until every interface has a role."})
	}

	var keys []string
	if len(p.dims) > 0 {
		groups, err := s.top(ctx, p)
		if err != nil {
			return nil, err
		}
		for _, g := range groups {
			row := g.row
			row.Values = make([]GroupValue, len(p.dims))
			for i, d := range p.dims {
				row.Values[i] = names.value(d, g.keys[i])
			}
			res.Rows = append(res.Rows, row)
			keys = append(keys, strings.Join(g.keys, keySep))
		}
	} else {
		res.Rows = append(res.Rows, Row{Values: []GroupValue{}, Bytes: total.Bytes, Packets: total.Packets, Flows: total.Flows})
	}

	// Other is whatever the top groups don't cover.
	other := Row{Values: []GroupValue{}, Other: true, Bytes: total.Bytes, Packets: total.Packets, Flows: total.Flows}
	for _, r := range res.Rows {
		other.Bytes -= min(other.Bytes, r.Bytes)
		other.Packets -= min(other.Packets, r.Packets)
		other.Flows -= min(other.Flows, r.Flows)
	}
	hasOther := len(p.dims) > 0 && (other.Bytes > 0 || other.Packets > 0 || other.Flows > 0)

	series, err := s.series(ctx, p, keys, len(res.Times), start)
	if err != nil {
		return nil, err
	}
	for i := range res.Rows {
		g := i + 1
		if len(p.dims) == 0 {
			g = 0
		}
		res.Rows[i].Series = p.rates(series[g], start)
	}
	res.Total.Series = p.rates(sumSeries(series), start)
	if hasOther {
		other.Series = p.rates(series[0], start)
		res.Other = &other
	}

	seconds := p.to.Sub(p.from).Seconds()
	totalValue := p.metricValue(res.Total.Bytes, res.Total.Packets, res.Total.Flows, seconds)
	res.Total.Value, res.Total.Percent = totalValue, 100
	fill := func(r *Row) {
		r.Value = p.metricValue(r.Bytes, r.Packets, r.Flows, seconds)
		if totalValue > 0 {
			r.Percent = r.Value / totalValue * 100
		}
	}
	for i := range res.Rows {
		fill(&res.Rows[i])
	}
	if res.Other != nil {
		fill(res.Other)
	}
	return res, nil
}

// keySep separates the dimensions of a group key. The group values are
// numbers, addresses, codes, and fixed words, which never contain it.
const keySep = "\x1f"

// plan validates a request and chooses what to read. With rawOnly, it
// always reads raw flow records.
func (s *Service) plan(ctx context.Context, req Request, rawOnly bool) (*plan, error) {
	p := &plan{metric: req.Metric, limit: req.Limit}
	if p.metric == "" {
		p.metric = MetricBPS
	}
	if !p.metric.Valid() {
		return nil, badRequest("Unknown metric %q. Use bps, bytes, packets, or flows.", req.Metric)
	}
	if p.limit == 0 {
		p.limit = DefaultLimit
	}
	if p.limit < 1 || p.limit > MaxLimit {
		return nil, badRequest("The number of top groups must be between 1 and %d.", MaxLimit)
	}

	// Group-by dimensions.
	if len(req.GroupBy) > MaxGroupBy {
		return nil, badRequest("Group by at most %d dimensions.", MaxGroupBy)
	}
	for _, name := range req.GroupBy {
		f, ok := query.LookupField(name)
		if !ok || !f.GroupBy {
			return nil, badRequest("%q can't be used to group by.", name)
		}
		if slices.ContainsFunc(p.dims, func(d query.Field) bool { return d.Name == f.Name }) {
			return nil, badRequest("%q is listed twice in group by.", name)
		}
		expr, _ := query.GroupExpr(f.Name)
		p.dims = append(p.dims, f)
		p.exprs = append(p.exprs, "toString("+expr+")")
	}

	// Filter.
	compiled, err := s.opts.Engine.Compile(ctx, req.Filter)
	if err != nil {
		return nil, err
	}

	// Time range: ending no later than now, and starting no earlier than
	// the oldest data kept at the chosen resolution.
	now := s.opts.Now().UTC().Truncate(time.Second)
	from, to := req.From.UTC().Truncate(time.Second), req.To.UTC().Truncate(time.Second)
	if from.IsZero() || to.IsZero() || !from.Before(to) {
		return nil, badRequest("The time range must end after it starts.")
	}
	if to.After(now) {
		to = now
		if !from.Before(to) {
			return nil, badRequest("The time range is in the future.")
		}
	}
	rawDays, err := retention(ctx, s.opts.RetentionDays, 30)
	if err != nil {
		return nil, err
	}
	rawOldest := now.Add(-time.Duration(rawDays) * 24 * time.Hour)
	wantHourly := !rawOnly && (to.Sub(from) > RollupAfter || from.Before(rawOldest))
	// rawField is a field the rollup doesn't have, if the request uses one.
	var rawField string
	for _, d := range p.dims {
		if !d.Rollup && rawField == "" {
			rawField = d.Label
		}
	}
	for _, name := range compiled.FieldsUsed {
		if f, ok := query.LookupField(name); ok && !f.Rollup && rawField == "" {
			rawField = f.Label
		}
	}

	if wantHourly && rawField == "" {
		hourlyDays, err := retention(ctx, s.opts.HourlyRetentionDays, 365)
		if err != nil {
			return nil, err
		}
		// The oldest whole hour kept.
		oldest := now.Add(-time.Duration(hourlyDays) * 24 * time.Hour)
		if t := oldest.Truncate(time.Hour); t.Before(oldest) {
			oldest = t.Add(time.Hour)
		}
		if from.Before(oldest) {
			if !to.After(oldest) {
				return nil, badRequest("Hourly traffic totals are kept for %d days; the time range is older than that.", hourlyDays)
			}
			from = oldest
			p.notices = append(p.notices, Notice{Code: NoticeRangeClamped,
				Message: fmt.Sprintf("Hourly traffic totals are kept for %d days, so the report starts with the oldest totals kept.", hourlyDays)})
		}
		// Hourly totals can't be split, so the range covers whole hours,
		// up to now.
		from = from.Truncate(time.Hour)
		if t := to.Truncate(time.Hour); t.Before(to) {
			to = t.Add(time.Hour)
			if to.After(now) {
				to = now
			}
		}
		p.resolution, p.table, p.timeCol = ResolutionHourly, s.opts.HourlyTable, "hour"
		p.step = max(StepFor(to.Sub(from)), time.Hour)
	} else {
		if from.Before(rawOldest) {
			if !to.After(rawOldest) {
				if rawField != "" {
					return nil, badRequest("This report uses %s, which only individual flow records have, and they are kept for %d days; the time range is older than that.", rawField, rawDays)
				}
				return nil, badRequest("Flow records are kept for %d days; the time range is older than that.", rawDays)
			}
			from = rawOldest
			msg := fmt.Sprintf("Flow records are kept for %d days, so the report starts with the oldest records kept.", rawDays)
			if rawField != "" {
				msg = fmt.Sprintf("This report uses %s, which only individual flow records have. They are kept for %d days, so the report starts with the oldest records kept.", rawField, rawDays)
			}
			p.notices = append(p.notices, Notice{Code: NoticeRangeClamped, Message: msg})
		}
		p.resolution, p.table, p.timeCol = ResolutionRaw, s.opts.Table, "time_received"
		p.step = StepFor(to.Sub(from))
	}
	p.from, p.to = from, to

	for _, n := range compiled.Notices {
		p.notices = append(p.notices, Notice{Code: NoticeFilter, Message: n.Message})
	}
	p.params = map[string]string{}
	for k, v := range compiled.Params {
		p.params[k] = v
	}
	p.params["t_from"] = from.Format(time.DateTime)
	p.params["t_to"] = to.Format(time.DateTime)
	p.params["t_step"] = fmt.Sprint(int64(p.step / time.Second))
	conds := []string{
		p.timeCol + " >= {t_from:DateTime('UTC')}",
		p.timeCol + " < {t_to:DateTime('UTC')}",
	}
	// Name dictionaries that don't exist yet read as empty.
	dicts, err := s.dictionaries(ctx)
	if err != nil {
		return nil, err
	}
	missing := func(name string) bool { return !dicts[name] }
	stubbed := map[string]bool{}
	stub := func(sql string) string {
		out, names := query.WithoutDictionaries(sql, missing)
		for _, n := range names {
			stubbed[n] = true
		}
		return out
	}
	if compiled.Where != "1" {
		conds = append(conds, "("+stub(compiled.Where)+")")
	}
	for i, e := range p.exprs {
		p.exprs[i] = stub(e)
	}

	// Counting once: leave out records on ignored interfaces.
	p.roles = dicts[query.DictInterfaces]
	p.direct, _ = query.GroupExpr("direction")
	p.directOut, _ = query.WithoutDictionaries(p.direct, missing)
	if p.roles {
		if !req.IncludeIgnored {
			conds = append(conds, p.direct+" != 'ignored'")
		}
	} else {
		p.notices = append(p.notices, Notice{Code: NoticeRolesUnavailable,
			Message: "Interface roles aren't available to reports yet, so traffic direction is unknown and every record is counted."})
	}
	delete(stubbed, query.DictInterfaces)
	if len(stubbed) > 0 {
		p.notices = append(p.notices, Notice{Code: NoticeNamesUnavailable,
			Message: "Subnet labels and names aren't available to reports yet, so conditions and groups that use them find no label or name."})
	}
	p.where = strings.Join(conds, " AND ")

	l := s.opts.Limits
	p.settings = clickhouse.Settings{
		"max_execution_time":     int(math.Ceil(l.MaxExecutionTime.Seconds())),
		"max_memory_usage":       l.MaxMemoryUsage,
		"max_rows_to_group_by":   l.MaxRowsToGroupBy,
		"group_by_overflow_mode": "throw",
		"readonly":               2,
	}
	return p, nil
}

// retention returns a retention in days from fn, or def if fn is nil or
// returns 0.
func retention(ctx context.Context, fn func(context.Context) (int, error), def int) (int, error) {
	if fn == nil {
		return def, nil
	}
	d, err := fn(ctx)
	if err != nil {
		return 0, fmt.Errorf("load retention: %w", err)
	}
	if d <= 0 {
		return def, nil
	}
	return d, nil
}

// flows returns the SQL that counts flow records: count() on raw records,
// the sum of the flows column on hourly totals. With a condition, it counts
// only the records that match it.
func (p *plan) flows(cond string) string {
	if p.resolution == ResolutionHourly {
		if cond == "" {
			return "sum(flows)"
		}
		return "sumIf(flows, " + cond + ")"
	}
	if cond == "" {
		return "count()"
	}
	return "countIf(" + cond + ")"
}

// metricValue returns the metric for totals over a range of seconds.
func (p *plan) metricValue(bytes, packets, flows uint64, seconds float64) float64 {
	switch p.metric {
	case MetricBytes:
		return float64(bytes)
	case MetricPackets:
		return float64(packets)
	case MetricFlows:
		return float64(flows)
	}
	if seconds <= 0 {
		return 0
	}
	return float64(bytes) * 8 / seconds
}

// bucket holds one time bucket's sums.
type bucket struct{ bytes, packets, flows uint64 }

// rates converts bucket sums to the metric. For bits per second, partial
// buckets at the ends of the range are divided by the part they cover.
func (p *plan) rates(b []bucket, start time.Time) []float64 {
	out := make([]float64, len(b))
	for i, x := range b {
		lo := start.Add(time.Duration(i) * p.step)
		hi := lo.Add(p.step)
		if hi.After(p.to) {
			hi = p.to
		}
		if lo.Before(p.from) {
			lo = p.from
		}
		seconds := hi.Sub(lo).Seconds()
		out[i] = p.metricValue(x.bytes, x.packets, x.flows, seconds)
	}
	return out
}

func sumSeries(series [][]bucket) []bucket {
	out := make([]bucket, len(series[0]))
	for _, s := range series {
		for i, b := range s {
			out[i].bytes += b.bytes
			out[i].packets += b.packets
			out[i].flows += b.flows
		}
	}
	return out
}

func (s *Service) totals(ctx context.Context, p *plan) (Row, []uint32, error) {
	unknown := "toUInt64(0), CAST([] AS Array(UInt32))"
	if p.roles {
		cond := p.direct + " = 'unknown'"
		unknown = p.flows(cond) + ", groupUniqArrayIf(20)(device_id, " + cond + ")"
	}
	q := "SELECT sum(bytes), sum(packets), " + p.flows("") + ", " + unknown + " FROM " + p.table + " WHERE " + p.where
	var (
		row     Row
		nUnk    uint64
		devices []uint32
	)
	if err := s.opts.Conn.QueryRow(ctx, q).Scan(&row.Bytes, &row.Packets, &row.Flows, &nUnk, &devices); err != nil {
		return Row{}, nil, queryError(err)
	}
	row.Values = []GroupValue{}
	slices.Sort(devices)
	return row, devices, nil
}

type group struct {
	keys []string
	row  Row
}

func (p *plan) orderColumn() string {
	switch p.metric {
	case MetricPackets:
		return "p"
	case MetricFlows:
		return "f"
	}
	return "b"
}

func (s *Service) top(ctx context.Context, p *plan) ([]group, error) {
	cols := make([]string, len(p.exprs))
	for i, e := range p.exprs {
		cols[i] = fmt.Sprintf("%s AS k%d", e, i)
	}
	keyNames := make([]string, len(p.exprs))
	for i := range keyNames {
		keyNames[i] = fmt.Sprintf("k%d", i)
	}
	q := "SELECT " + strings.Join(cols, ", ") + ", sum(bytes) AS b, sum(packets) AS p, " + p.flows("") + " AS f" +
		" FROM " + p.table + " WHERE " + p.where +
		" GROUP BY " + strings.Join(keyNames, ", ") +
		" ORDER BY " + p.orderColumn() + " DESC, " + strings.Join(keyNames, ", ") +
		fmt.Sprintf(" LIMIT %d", p.limit)
	rows, err := s.opts.Conn.Query(ctx, q)
	if err != nil {
		return nil, queryError(err)
	}
	defer rows.Close()
	var out []group
	for rows.Next() {
		g := group{keys: make([]string, len(p.exprs))}
		dest := make([]any, 0, len(p.exprs)+3)
		for i := range g.keys {
			dest = append(dest, &g.keys[i])
		}
		dest = append(dest, &g.row.Bytes, &g.row.Packets, &g.row.Flows)
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, queryError(err)
	}
	return out, nil
}

// series returns the sums per time bucket: index 0 is Other (or the total
// without group-by), index i the i-th key.
func (s *Service) series(ctx context.Context, p *plan, keys []string, n int, start time.Time) ([][]bucket, error) {
	out := make([][]bucket, len(keys)+1)
	for i := range out {
		out[i] = make([]bucket, n)
	}
	group := "toUInt64(0)"
	if len(keys) > 0 {
		key := p.exprs[0]
		if len(p.exprs) > 1 {
			key = "arrayStringConcat([" + strings.Join(p.exprs, ", ") + "], '\\x1F')"
		}
		group = "toUInt64(indexOf({t_keys:Array(String)}, " + key + "))"
		p.params["t_keys"] = stringArray(keys)
		ctx = clickhouse.Context(ctx, clickhouse.WithParameters(p.params), clickhouse.WithSettings(p.settings))
	}
	q := "SELECT toUnixTimestamp(toStartOfInterval(" + p.timeCol + ", toIntervalSecond({t_step:UInt32}))) AS t, " +
		group + " AS g, sum(bytes), sum(packets), " + p.flows("") +
		" FROM " + p.table + " WHERE " + p.where + " GROUP BY t, g"
	rows, err := s.opts.Conn.Query(ctx, q)
	if err != nil {
		return nil, queryError(err)
	}
	defer rows.Close()
	stepSec := int64(p.step / time.Second)
	for rows.Next() {
		var (
			t uint32
			g uint64
			b bucket
		)
		if err := rows.Scan(&t, &g, &b.bytes, &b.packets, &b.flows); err != nil {
			return nil, err
		}
		i := (int64(t) - start.Unix()) / stepSec
		if i < 0 || i >= int64(n) || g >= uint64(len(out)) {
			continue
		}
		out[g][i] = b
	}
	if err := rows.Err(); err != nil {
		return nil, queryError(err)
	}
	return out, nil
}

// stringArray writes a ClickHouse Array(String) parameter value.
func stringArray(values []string) string {
	esc := strings.NewReplacer(`\`, `\\`, `'`, `\'`)
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = "'" + esc.Replace(v) + "'"
	}
	return "[" + strings.Join(quoted, ",") + "]"
}

// ClickHouse error codes the reports turn into plain errors.
const (
	chBadArguments        = 36
	chTooManyRows         = 158
	chTimeoutExceeded     = 159
	chMemoryLimitExceeded = 241
)

// queryError turns ClickHouse errors that come from limits or missing
// dictionaries into plain errors.
func queryError(err error) error {
	var ex *clickhouse.Exception
	if !errors.As(err, &ex) {
		if errors.Is(err, context.DeadlineExceeded) {
			return ErrTimeout
		}
		return err
	}
	switch {
	case ex.Code == chTimeoutExceeded:
		return ErrTimeout
	case ex.Code == chMemoryLimitExceeded:
		return ErrTooMuchMemory
	case ex.Code == chTooManyRows:
		return ErrTooManyGroups
	case ex.Code == chBadArguments && strings.Contains(ex.Message, "Dictionary") && strings.Contains(ex.Message, "not found"):
		return ErrNamesUnavailable
	}
	return err
}
