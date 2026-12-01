package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/storage"
)

func TestStorageAPI(t *testing.T) {
	pg := uint64(9)
	rep := storage.Report{
		MeasuredAt:    time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC),
		Flows:         storage.TableUsage{Bytes: 3000, Rows: 30},
		Hourly:        storage.TableUsage{Bytes: 100, Rows: 10},
		PostgresBytes: &pg,
		Disk:          &storage.Disk{Path: "/var/lib/clickhouse/", FreeBytes: 10, TotalBytes: 100},
		Days:          []storage.Day{{Date: "2026-11-29", FlowBytes: 1000, HourlyBytes: 30, Complete: true}},
		Growth: storage.Growth{FlowBytesPerDay: 1000, HourlyBytesPerDay: 30,
			Method: storage.MethodLatestDay, CompleteDays: 1, Confidence: storage.ConfidenceLow},
		Retention: storage.Retention{FlowDays: 30, HourlyDays: 365},
		Projection: &storage.Projection{FlowDays: 30, HourlyDays: 365, FlowBytes: 31000, HourlyBytes: 11880,
			TotalBytes: 42880, AdditionalBytes: 39780},
		Warnings: []string{storage.WarningProjectionExceedsFree, storage.WarningLowFreeSpace},
	}
	var fail error
	admin, viewer := setupWithOptions(t, WithStorage(slog.New(slog.DiscardHandler), func(context.Context) (storage.Report, error) {
		return rep, fail
	}))
	anon := &client{t: t, h: admin.h}
	expectStatus(t, anon.do(http.MethodGet, "/api/storage", ""), http.StatusUnauthorized)
	expectStatus(t, viewer.do(http.MethodGet, "/api/storage", ""), http.StatusForbidden)

	rec := admin.do(http.MethodGet, "/api/storage", "")
	expectStatus(t, rec, http.StatusOK)
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	growth, _ := raw["growth"].(map[string]any)
	projection, _ := raw["projection"].(map[string]any)
	disk, _ := raw["disk"].(map[string]any)
	if raw["postgres_bytes"] != 9.0 || growth["flow_bytes_per_day"] != 1000.0 || growth["confidence"] != "low" ||
		projection["additional_bytes"] != 39780.0 || disk["free_bytes"] != 10.0 ||
		len(raw["warnings"].([]any)) != 2 || len(raw["days"].([]any)) != 1 {
		t.Errorf("report = %s", rec.Body.String())
	}

	fail = errors.New("unreachable")
	expectStatus(t, admin.do(http.MethodGet, "/api/storage", ""), http.StatusServiceUnavailable)
}
