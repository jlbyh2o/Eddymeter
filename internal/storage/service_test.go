package storage

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"testing"
	"time"
)

func TestServiceReport(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	const gb = 1_000_000_000
	usage := ClickHouseUsage{
		Flows:      TableUsage{Bytes: 3 * gb, Rows: 1000},
		Hourly:     TableUsage{Bytes: 1 * gb, Rows: 100},
		OtherBytes: 42,
		Days: []Day{
			day("2026-11-28", 1*gb, gb/10, true),
			day("2026-11-29", 1*gb, gb/10, true),
			day("2026-11-30", gb/2, gb/20, false),
		},
		Disk: &Disk{Path: "/var/lib/clickhouse/", FreeBytes: 40 * gb, TotalBytes: 100 * gb},
	}
	reads := 0
	ret := Retention{FlowDays: 30, HourlyDays: 365}
	svc := New(Options{
		PostgresSize: func(context.Context) (uint64, error) { return 7, nil },
		Retention:    func() Retention { return ret },
		Now:          func() time.Time { return now },
		read: func(_ context.Context, at time.Time) (ClickHouseUsage, error) {
			if !at.Equal(now) {
				t.Errorf("read at %v, want %v", at, now)
			}
			reads++
			return usage, nil
		},
	})

	r, err := svc.Report(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.Growth.FlowBytesPerDay != gb || r.Growth.HourlyBytesPerDay != gb/10 || r.Growth.Method != MethodMedian {
		t.Errorf("growth = %+v", r.Growth)
	}
	wantProjection := Projection{FlowDays: 30, HourlyDays: 365, FlowBytes: 31 * gb, HourlyBytes: 39_600_000_000,
		TotalBytes: 70_600_000_000, AdditionalBytes: 66_600_000_000}
	if r.Projection == nil || *r.Projection != wantProjection {
		t.Errorf("projection = %+v, want %+v", r.Projection, wantProjection)
	}
	if !reflect.DeepEqual(r.Warnings, []string{WarningProjectionExceedsFree}) {
		t.Errorf("warnings = %v", r.Warnings)
	}
	if r.PostgresBytes == nil || *r.PostgresBytes != 7 || r.OtherClickHouseBytes != 42 ||
		r.Flows != usage.Flows || r.Hourly != usage.Hourly || r.Retention != ret || !r.MeasuredAt.Equal(now) {
		t.Errorf("report = %+v", r)
	}

	// A shorter retention fits, and the measurement is reused.
	ret = Retention{FlowDays: 7, HourlyDays: 90}
	now = now.Add(30 * time.Second)
	r, err = svc.Report(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if reads != 1 {
		t.Errorf("reads = %d, want 1", reads)
	}
	if r.Projection.TotalBytes != 8*gb+12_100_000_000 || len(r.Warnings) != 0 {
		t.Errorf("projection = %+v, warnings %v", r.Projection, r.Warnings)
	}

	// After a minute, it is measured again.
	now = now.Add(time.Minute)
	if _, err := svc.Report(context.Background()); err != nil {
		t.Fatal(err)
	}
	if reads != 2 {
		t.Errorf("reads = %d, want 2", reads)
	}
}

func TestServiceReportWithoutData(t *testing.T) {
	svc := New(Options{
		PostgresSize: func(context.Context) (uint64, error) { return 0, errors.New("down") },
		Logger:       slog.New(slog.DiscardHandler),
		read: func(context.Context, time.Time) (ClickHouseUsage, error) {
			return ClickHouseUsage{}, nil
		},
	})
	r, err := svc.Report(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.Projection != nil || r.Growth.Known() || r.PostgresBytes != nil || r.Disk != nil ||
		r.Days == nil || r.Warnings == nil {
		t.Errorf("report = %+v", r)
	}
}

func TestServiceReportError(t *testing.T) {
	calls := 0
	svc := New(Options{read: func(context.Context, time.Time) (ClickHouseUsage, error) {
		calls++
		return ClickHouseUsage{}, errors.New("unreachable")
	}})
	for range 2 {
		if _, err := svc.Report(context.Background()); err == nil {
			t.Error("Report succeeded")
		}
	}
	// Failures aren't cached.
	if calls != 2 {
		t.Errorf("calls = %d, want 2", calls)
	}
}

func TestServiceSharesMeasurement(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 2)
	reads := 0
	svc := New(Options{read: func(ctx context.Context, _ time.Time) (ClickHouseUsage, error) {
		reads++
		started <- struct{}{}
		<-release
		// The first request was canceled, but the shared measurement
		// goes on.
		return ClickHouseUsage{OtherBytes: 1}, ctx.Err()
	}})

	first, cancelFirst := context.WithCancel(context.Background())
	firstErr := make(chan error, 1)
	go func() {
		_, err := svc.Report(first)
		firstErr <- err
	}()
	<-started
	second := make(chan Report, 1)
	go func() {
		r, err := svc.Report(context.Background())
		if err != nil {
			t.Error(err)
		}
		second <- r
	}()
	cancelFirst()
	// Give the second request time to start waiting.
	time.Sleep(10 * time.Millisecond)
	close(release)
	if err := <-firstErr; err != nil {
		t.Errorf("first request: %v", err)
	}
	if r := <-second; r.OtherClickHouseBytes != 1 {
		t.Errorf("second report = %+v", r)
	}
	if reads != 1 {
		t.Errorf("reads = %d, want 1", reads)
	}
}
