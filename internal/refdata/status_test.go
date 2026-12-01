package refdata

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/store/postgres"
)

// TestPostgresStore needs a running PostgreSQL server. Start the development
// databases with `mise run db:up`; the mise environment sets the URL.
func TestPostgresStore(t *testing.T) {
	url := os.Getenv("FLOWALYZER_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("FLOWALYZER_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	pool, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer pool.Close()
	if _, err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if _, err := pool.Exec(ctx, "DELETE FROM reference_data"); err != nil {
		t.Fatal(err)
	}

	store := NewPostgresStore(pool)
	checked := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	want := Status{
		Name: DatasetASN, Source: "DB-IP Lite", Version: "2026-11", State: StateOK,
		UpdatedAt: checked.Add(-time.Hour), CheckedAt: checked,
	}
	if err := store.SaveStatus(ctx, want); err != nil {
		t.Fatalf("SaveStatus: %v", err)
	}
	// A second save replaces the first; zero times are stored as NULL.
	offline := Status{Name: DatasetCountry, Source: "DB-IP Lite", State: StateOffline, Message: "no route to host", CheckedAt: checked}
	for range 2 {
		if err := store.SaveStatus(ctx, offline); err != nil {
			t.Fatalf("SaveStatus: %v", err)
		}
	}
	if err := store.SaveStatus(ctx, Status{}); err == nil {
		t.Error("SaveStatus accepted an empty name")
	}

	got, err := store.LoadStatus(ctx)
	if err != nil {
		t.Fatalf("LoadStatus: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("LoadStatus returned %d rows: %+v", len(got), got)
	}
	if got[0] != want {
		t.Errorf("row 0 = %+v, want %+v", got[0], want)
	}
	if got[1] != offline {
		t.Errorf("row 1 = %+v, want %+v", got[1], offline)
	}

	// A Manager restores the stored state.
	m := New(Options{DataDir: t.TempDir(), Store: store})
	m.Load(ctx)
	st := statusOf(t, m, DatasetCountry)
	if st.State != StateOffline || st.Message != "no route to host" || !st.CheckedAt.Equal(checked) || st.Loaded {
		t.Errorf("restored status = %+v", st)
	}
}

// TestPostgresSourceSwitch switches sources with the status in PostgreSQL,
// including a restart after a failed switch.
func TestPostgresSourceSwitch(t *testing.T) {
	url := os.Getenv("FLOWALYZER_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("FLOWALYZER_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	pool, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer pool.Close()
	if _, err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if _, err := pool.Exec(ctx, "DELETE FROM reference_data"); err != nil {
		t.Fatal(err)
	}

	f := newFixture(t)
	geo := newFakeGeoServer(t)
	f.srv.publish("2026-11", buildASDB(t, defaultAS), buildCountryDB(t, defaultCountries))
	geo.publishIPinfo(buildIPinfoDB(t, defaultIPinfo, "2026-11-14"))
	store := NewPostgresStore(pool)
	f.statusStore = store
	newManager := func(cfg GeoConfig) *Manager { return f.geoManager(t, geo, cfg) }

	m := newManager(GeoConfig{})
	m.CheckNow(ctx)
	m.SetGeoConfig(GeoConfig{Source: SourceIPinfo, IPinfoToken: "wrong"})
	m.CheckNow(ctx)
	if m.LookupAS(quad9) != 0 || m.LookupAS(cloudflare) != 13335 {
		t.Fatal("a failed switch replaced the data")
	}

	// After a restart, the DB-IP data is used and the failure is shown.
	m = newManager(GeoConfig{Source: SourceIPinfo, IPinfoToken: "wrong"})
	if m.LookupAS(cloudflare) != 13335 {
		t.Error("the DB-IP data was not loaded after a restart")
	}
	st := statusOf(t, m, DatasetASN)
	if st.State != StateRejected || st.Source != "DB-IP Lite" || !strings.Contains(st.Message, "stays in use") {
		t.Errorf("status after a restart = %+v", st)
	}

	m.SetGeoConfig(ipinfoCfg)
	m.CheckNow(ctx)
	if m.LookupAS(quad9) != 19281 {
		t.Error("the switch with the right token failed")
	}
	stored, err := store.LoadStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range stored {
		if (s.Name == DatasetASN || s.Name == DatasetCountry) &&
			(s.Source != "IPinfo Lite" || s.State != StateOK || s.Version != "2026-11-14") {
			t.Errorf("stored status = %+v", s)
		}
	}
}
