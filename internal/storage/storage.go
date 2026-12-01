// Package storage reports how much disk space flow data uses, estimates how
// fast it grows, and projects how much the retention settings will need.
//
// The sizes come from ClickHouse's system tables: active parts of the flows
// table and its hourly rollup, and the free space on the disks the flows
// table is stored on. The growth rate is measured from the flows table's
// daily partitions and the hourly rollup's rows per day.
package storage

import (
	"cmp"
	"slices"
	"time"
)

// Growth estimate methods.
const (
	// MethodMedian is the median of the last complete days, up to
	// MedianDays of them.
	MethodMedian = "median"
	// MethodLatestDay is the only complete day.
	MethodLatestDay = "latest_day"
	// MethodPartialDay extrapolates from the flows received so far, when
	// no day is complete yet.
	MethodPartialDay = "partial_day"
	// MethodNone means there is too little data for an estimate.
	MethodNone = "none"
)

// Confidence levels of a growth estimate.
const (
	ConfidenceHigh   = "high"
	ConfidenceMedium = "medium"
	ConfidenceLow    = "low"
	ConfidenceNone   = "none"
)

// Warnings about disk space.
const (
	// WarningProjectionExceedsFree means the flow data the retention
	// settings need at the current rate doesn't fit in the free space
	// while leaving the disk's Reserve free.
	WarningProjectionExceedsFree = "projection_exceeds_free"
	// WarningLowFreeSpace means the ClickHouse disk has less than
	// LowFreeFraction or LowFreeBytes free.
	WarningLowFreeSpace = "low_free_space"
)

const (
	// MedianDays is how many complete days the growth estimate uses.
	MedianDays = 7
	// MinPartialSample is the least amount of data extrapolated to a
	// day. Below it, small unmerged parts make the size per flow
	// misleading.
	MinPartialSample = time.Hour
	// LowFreeFraction is the share of the disk below which free space is
	// low.
	LowFreeFraction = 0.10
	// LowFreeBytes is the free space below which it is low, whatever the
	// disk size.
	LowFreeBytes = 5_000_000_000
	// ExtraFlowDays is the extra raw data kept beyond the retention: flow
	// records are deleted a whole day at a time, once the day's last
	// second is past the retention, so up to a day more stays on disk.
	ExtraFlowDays = 1
	// ExtraHourlyDays is the extra hourly data kept beyond the retention:
	// hourly totals are deleted a whole month at a time, once the month's
	// last hour is past the retention, so up to a month more stays on disk.
	ExtraHourlyDays = 31
)

// Day is the flow data received on one UTC day.
type Day struct {
	// Date is the day, as YYYY-MM-DD.
	Date string `json:"date"`
	// FlowBytes is the size of the day's flow records on disk.
	FlowBytes uint64 `json:"flow_bytes"`
	// HourlyBytes is the estimated size of the day's hourly totals on
	// disk: its rows times the rollup's average size per row.
	HourlyBytes uint64 `json:"hourly_bytes"`
	// Complete reports whether flows arrived for the whole day: the day
	// is over, and its first flow arrived in its first hour.
	Complete bool `json:"complete"`
}

// Sample is the flow data received since flows started arriving, used for
// an estimate when no day is complete yet.
type Sample struct {
	FlowBytes   uint64
	HourlyBytes uint64
	// Span is the time from the first flow to now.
	Span time.Duration
}

// Growth is the estimated amount of flow data added per day.
type Growth struct {
	FlowBytesPerDay   uint64 `json:"flow_bytes_per_day"`
	HourlyBytesPerDay uint64 `json:"hourly_bytes_per_day"`
	// Method is how the estimate was made; one of the Method constants.
	Method string `json:"method"`
	// CompleteDays is the number of complete days the estimate uses.
	CompleteDays int `json:"complete_days"`
	// SampleHours is the hours of data a partial-day estimate
	// extrapolates from.
	SampleHours float64 `json:"sample_hours"`
	// Confidence is one of the Confidence constants.
	Confidence string `json:"confidence"`
}

// Known reports whether g is an estimate.
func (g Growth) Known() bool { return g.Method != MethodNone }

// EstimateGrowth estimates the daily growth of flow data from days, which
// may be in any order and may include incomplete days, and sample, the data
// received so far.
//
// It uses the median of the last MedianDays complete days. Without a
// complete day, it extrapolates sample to a day if it spans at least
// MinPartialSample.
func EstimateGrowth(days []Day, sample Sample) Growth {
	var complete []Day
	for _, d := range days {
		if d.Complete {
			complete = append(complete, d)
		}
	}
	slices.SortFunc(complete, func(a, b Day) int { return cmp.Compare(a.Date, b.Date) })
	if len(complete) > MedianDays {
		complete = complete[len(complete)-MedianDays:]
	}

	switch n := len(complete); n {
	case 0:
		if sample.Span < MinPartialSample || sample.FlowBytes == 0 {
			return Growth{Method: MethodNone, Confidence: ConfidenceNone}
		}
		scale := float64(24*time.Hour) / float64(sample.Span)
		return Growth{
			FlowBytesPerDay:   uint64(float64(sample.FlowBytes) * scale),
			HourlyBytesPerDay: uint64(float64(sample.HourlyBytes) * scale),
			Method:            MethodPartialDay,
			SampleHours:       sample.Span.Hours(),
			Confidence:        ConfidenceLow,
		}
	case 1:
		return Growth{
			FlowBytesPerDay:   complete[0].FlowBytes,
			HourlyBytesPerDay: complete[0].HourlyBytes,
			Method:            MethodLatestDay,
			CompleteDays:      1,
			Confidence:        ConfidenceLow,
		}
	default:
		flows := make([]uint64, n)
		hourly := make([]uint64, n)
		for i, d := range complete {
			flows[i], hourly[i] = d.FlowBytes, d.HourlyBytes
		}
		g := Growth{
			FlowBytesPerDay:   median(flows),
			HourlyBytesPerDay: median(hourly),
			Method:            MethodMedian,
			CompleteDays:      n,
			Confidence:        ConfidenceMedium,
		}
		if n >= MedianDays {
			g.Confidence = ConfidenceHigh
		}
		return g
	}
}

// median returns the median of values, averaging the middle two of an even
// count. It sorts values.
func median(values []uint64) uint64 {
	if len(values) == 0 {
		return 0
	}
	slices.Sort(values)
	mid := len(values) / 2
	if len(values)%2 == 1 {
		return values[mid]
	}
	a, b := values[mid-1], values[mid]
	return a/2 + b/2 + (a%2+b%2)/2
}

// Projection is the disk space flow data will use once the retention
// periods are reached, at the current growth rate.
type Projection struct {
	FlowDays   int `json:"flow_days"`
	HourlyDays int `json:"hourly_days"`
	// FlowBytes is the flow records kept: the retention plus
	// ExtraFlowDays.
	FlowBytes uint64 `json:"flow_bytes"`
	// HourlyBytes is the hourly totals kept: the retention plus
	// ExtraHourlyDays.
	HourlyBytes uint64 `json:"hourly_bytes"`
	TotalBytes  uint64 `json:"total_bytes"`
	// AdditionalBytes is how much more than the flow data on disk now
	// the projection needs; 0 if it needs less.
	AdditionalBytes uint64 `json:"additional_bytes"`
}

// Project returns the disk space flow data will use when raw records are
// kept for flowDays and hourly totals for hourlyDays, at growth g. current
// is the size of the flow data on disk now.
func Project(g Growth, flowDays, hourlyDays int, current uint64) Projection {
	p := Projection{
		FlowDays:    flowDays,
		HourlyDays:  hourlyDays,
		FlowBytes:   g.FlowBytesPerDay * uint64(max(flowDays, 0)+ExtraFlowDays),
		HourlyBytes: g.HourlyBytesPerDay * uint64(max(hourlyDays, 0)+ExtraHourlyDays),
	}
	p.TotalBytes = p.FlowBytes + p.HourlyBytes
	if p.TotalBytes > current {
		p.AdditionalBytes = p.TotalBytes - current
	}
	return p
}

// Disk is the space on the disks ClickHouse stores flows on.
type Disk struct {
	// Path is the disk's path in the ClickHouse server, or several joined
	// with ", " when the flows table spans more than one disk.
	Path       string `json:"path"`
	FreeBytes  uint64 `json:"free_bytes"`
	TotalBytes uint64 `json:"total_bytes"`
}

// Reserve is the free space that should always stay free: LowFreeFraction
// of the disk, and at least LowFreeBytes. ClickHouse needs room to merge
// parts, and stops storing flows when the disk is full.
func (d Disk) Reserve() uint64 {
	return max(LowFreeBytes, uint64(float64(d.TotalBytes)*LowFreeFraction))
}

// LowFree reports whether the disk has less than its Reserve free.
func (d Disk) LowFree() bool { return d.FreeBytes < d.Reserve() }

// Fits reports whether the disk has room for p while keeping its Reserve
// free.
func (d Disk) Fits(p Projection) bool {
	if p.AdditionalBytes == 0 {
		return true
	}
	return d.FreeBytes >= d.Reserve() && p.AdditionalBytes <= d.FreeBytes-d.Reserve()
}

// Warnings returns the disk space warnings for disk and projection p; both
// may be nil when unknown.
func Warnings(disk *Disk, p *Projection) []string {
	out := []string{}
	if disk == nil {
		return out
	}
	if p != nil && !disk.Fits(*p) {
		out = append(out, WarningProjectionExceedsFree)
	}
	if disk.LowFree() {
		out = append(out, WarningLowFreeSpace)
	}
	return out
}
