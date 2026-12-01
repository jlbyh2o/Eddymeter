package storage

import (
	"reflect"
	"testing"
	"time"
)

func day(date string, flowBytes, hourlyBytes uint64, complete bool) Day {
	return Day{Date: date, FlowBytes: flowBytes, HourlyBytes: hourlyBytes, Complete: complete}
}

func TestEstimateGrowth(t *testing.T) {
	week := []Day{
		day("2026-11-21", 900, 90, true), // older than the last 7 complete days
		day("2026-11-22", 100, 10, true),
		day("2026-11-23", 700, 70, true),
		day("2026-11-24", 200, 20, true),
		day("2026-11-25", 600, 60, true),
		day("2026-11-26", 300, 30, true),
		day("2026-11-27", 500, 50, true),
		day("2026-11-28", 400, 40, true),
		day("2026-11-29", 5000, 500, false), // incomplete: ignored
	}
	tests := []struct {
		name   string
		days   []Day
		sample Sample
		want   Growth
	}{
		{
			name: "median of the last seven complete days",
			days: week,
			want: Growth{FlowBytesPerDay: 400, HourlyBytesPerDay: 40, Method: MethodMedian,
				CompleteDays: 7, Confidence: ConfidenceHigh},
		},
		{
			name: "order does not matter",
			days: []Day{week[8], week[3], week[0], week[7], week[1], week[5], week[2], week[6], week[4]},
			want: Growth{FlowBytesPerDay: 400, HourlyBytesPerDay: 40, Method: MethodMedian,
				CompleteDays: 7, Confidence: ConfidenceHigh},
		},
		{
			name: "median of an even count averages the middle two",
			days: []Day{day("2026-11-27", 101, 11, true), day("2026-11-28", 300, 30, true),
				day("2026-11-29", 200, 20, true), day("2026-11-30", 400, 40, true)},
			want: Growth{FlowBytesPerDay: 250, HourlyBytesPerDay: 25, Method: MethodMedian,
				CompleteDays: 4, Confidence: ConfidenceMedium},
		},
		{
			name: "one complete day",
			days: []Day{day("2026-11-28", 100, 10, false), day("2026-11-29", 300, 30, true),
				day("2026-11-30", 50, 5, false)},
			sample: Sample{FlowBytes: 450, HourlyBytes: 45, Span: 50 * time.Hour},
			want: Growth{FlowBytesPerDay: 300, HourlyBytesPerDay: 30, Method: MethodLatestDay,
				CompleteDays: 1, Confidence: ConfidenceLow},
		},
		{
			name:   "partial day is extrapolated",
			days:   []Day{day("2026-11-30", 600, 60, false)},
			sample: Sample{FlowBytes: 600, HourlyBytes: 60, Span: 6 * time.Hour},
			want: Growth{FlowBytesPerDay: 2400, HourlyBytesPerDay: 240, Method: MethodPartialDay,
				SampleHours: 6, Confidence: ConfidenceLow},
		},
		{
			name:   "too short a sample",
			days:   []Day{day("2026-11-30", 600, 60, false)},
			sample: Sample{FlowBytes: 600, HourlyBytes: 60, Span: 59 * time.Minute},
			want:   Growth{Method: MethodNone, Confidence: ConfidenceNone},
		},
		{
			name: "no flows",
			want: Growth{Method: MethodNone, Confidence: ConfidenceNone},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := EstimateGrowth(tt.days, tt.sample)
			if got != tt.want {
				t.Errorf("EstimateGrowth = %+v, want %+v", got, tt.want)
			}
			if got.Known() != (tt.want.Method != MethodNone) {
				t.Errorf("Known = %v", got.Known())
			}
		})
	}
}

func TestMedianDoesNotOverflow(t *testing.T) {
	const big = ^uint64(0) - 1
	if got := median([]uint64{big, big}); got != big {
		t.Errorf("median = %d, want %d", got, big)
	}
	if got := median([]uint64{3, 4}); got != 3 {
		t.Errorf("median(3, 4) = %d, want 3", got)
	}
}

func TestProject(t *testing.T) {
	g := Growth{FlowBytesPerDay: 1000, HourlyBytesPerDay: 10, Method: MethodMedian}
	tests := []struct {
		name             string
		flowDays, hourly int
		current          uint64
		want             Projection
	}{
		{
			name: "defaults", flowDays: 30, hourly: 365, current: 5000,
			// 31 days of flow records and 396 days of hourly totals.
			want: Projection{FlowDays: 30, HourlyDays: 365, FlowBytes: 31_000, HourlyBytes: 3_960,
				TotalBytes: 34_960, AdditionalBytes: 29_960},
		},
		{
			name: "shorter than what is on disk", flowDays: 1, hourly: 7, current: 100_000,
			want: Projection{FlowDays: 1, HourlyDays: 7, FlowBytes: 2_000, HourlyBytes: 380,
				TotalBytes: 2_380},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Project(g, tt.flowDays, tt.hourly, tt.current); got != tt.want {
				t.Errorf("Project = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestWarnings(t *testing.T) {
	const gb = 1_000_000_000
	roomy := &Disk{FreeBytes: 500 * gb, TotalBytes: 1000 * gb}
	tests := []struct {
		name string
		disk *Disk
		p    *Projection
		want []string
	}{
		{name: "unknown disk", p: &Projection{AdditionalBytes: 1 << 62}, want: []string{}},
		// 100 GB of the 500 GB free should stay free.
		{name: "fits", disk: roomy, p: &Projection{AdditionalBytes: 400 * gb}, want: []string{}},
		{name: "no projection", disk: roomy, want: []string{}},
		{
			name: "projection leaves too little free", disk: roomy, p: &Projection{AdditionalBytes: 401 * gb},
			want: []string{WarningProjectionExceedsFree},
		},
		{
			name: "under 10 percent free", disk: &Disk{FreeBytes: 99 * gb, TotalBytes: 1000 * gb},
			want: []string{WarningLowFreeSpace},
		},
		{
			name: "under 5 GB free", disk: &Disk{FreeBytes: 4 * gb, TotalBytes: 20 * gb},
			p:    &Projection{AdditionalBytes: 5 * gb},
			want: []string{WarningProjectionExceedsFree, WarningLowFreeSpace},
		},
		{
			name: "10 percent and 5 GB free", disk: &Disk{FreeBytes: 5 * gb, TotalBytes: 50 * gb},
			p:    &Projection{},
			want: []string{},
		},
		{
			name: "low free space and the projection needs more", disk: &Disk{FreeBytes: 4 * gb, TotalBytes: 50 * gb},
			p:    &Projection{AdditionalBytes: 1},
			want: []string{WarningProjectionExceedsFree, WarningLowFreeSpace},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Warnings(tt.disk, tt.p); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Warnings = %v, want %v", got, tt.want)
			}
		})
	}
}
