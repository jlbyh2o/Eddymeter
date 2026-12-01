package settings_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jlbyh2o/Eddymeter/internal/secrets"
	"github.com/jlbyh2o/Eddymeter/internal/settings"
	"github.com/jlbyh2o/Eddymeter/internal/settings/settingstest"
)

func newBox(t *testing.T, fill byte) *secrets.Box {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = fill
	}
	box, err := secrets.NewBox(key)
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func newServiceWithBox(t *testing.T, store settings.Store, box *secrets.Box) *settings.Service {
	t.Helper()
	svc := settings.New(settings.Options{Store: store, Secrets: box})
	if err := svc.Load(context.Background()); err != nil {
		t.Fatalf("Load: %v", err)
	}
	return svc
}

func TestReferenceDataCredentials(t *testing.T) {
	ctx := context.Background()
	store := settingstest.NewStore()
	box := newBox(t, 1)
	svc := newServiceWithBox(t, store, box)

	// Each source requires its credentials.
	_, err := svc.SetReferenceData(ctx, settings.ReferenceData{GeoSource: settings.GeoSourceMaxMind})
	if got := fieldErrors(t, err); got["maxmind_account_id"] == "" || got["maxmind_license_key"] == "" {
		t.Errorf("errors without MaxMind credentials = %v", got)
	}
	_, err = svc.SetReferenceData(ctx, settings.ReferenceData{GeoSource: settings.GeoSourceIPinfo})
	if got := fieldErrors(t, err); got["ipinfo_token"] == "" {
		t.Errorf("errors without an IPinfo token = %v", got)
	}
	_, err = svc.SetReferenceData(ctx, settings.ReferenceData{GeoSource: settings.GeoSourceIP2Location})
	if got := fieldErrors(t, err); got["ip2location_token"] == "" {
		t.Errorf("errors without an IP2Location token = %v", got)
	}
	// IP2Location tokens are checked for form, since testing one would
	// count as a download.
	_, err = svc.SetReferenceData(ctx, settings.ReferenceData{
		GeoSource: settings.GeoSourceIP2Location, IP2LocationToken: "abc-123_x",
	})
	if got := fieldErrors(t, err); got["ip2location_token"] != "The download token has only letters and digits." {
		t.Errorf("errors for an invalid IP2Location token = %v", got)
	}
	_, err = svc.SetReferenceData(ctx, settings.ReferenceData{
		GeoSource: settings.GeoSourceMaxMind, MaxMindAccountID: "12ab", MaxMindLicenseKey: "has space",
	})
	if got := fieldErrors(t, err); got["maxmind_account_id"] == "" || got["maxmind_license_key"] == "" {
		t.Errorf("errors for invalid MaxMind credentials = %v", got)
	}
	_, err = svc.SetReferenceData(ctx, settings.ReferenceData{
		GeoSource: settings.GeoSourceIPinfo, IPinfoToken: strings.Repeat("a", settings.MaxCredentialLength+1),
	})
	if got := fieldErrors(t, err); got["ipinfo_token"] == "" {
		t.Errorf("errors for a long token = %v", got)
	}

	got, err := svc.SetReferenceData(ctx, settings.ReferenceData{
		GeoSource: settings.GeoSourceMaxMind, MaxMindAccountID: " 123456 ", MaxMindLicenseKey: " abc_DEF123 ",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := settings.ReferenceData{GeoSource: settings.GeoSourceMaxMind, MaxMindAccountID: "123456", MaxMindLicenseKey: "abc_DEF123"}
	if got.ReferenceData != want {
		t.Errorf("saved = %+v, want %+v", got.ReferenceData, want)
	}

	// The key is stored encrypted.
	stored := store.Values()
	if strings.Contains(stored[settings.KeyMaxMindLicenseKey], "abc_DEF123") || !strings.Contains(stored[settings.KeyMaxMindLicenseKey], "sealed") {
		t.Errorf("stored license key = %s", stored[settings.KeyMaxMindLicenseKey])
	}
	if stored[settings.KeyIPinfoToken] != `""` || stored[settings.KeyMaxMindAccountID] != `"123456"` {
		t.Errorf("stored = %v", stored)
	}

	// JSON never contains the secrets.
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "abc_DEF123") ||
		!strings.Contains(string(raw), `"maxmind_license_key_set":true`) ||
		!strings.Contains(string(raw), `"ipinfo_token_set":false`) ||
		!strings.Contains(string(raw), `"maxmind_account_id":"123456"`) {
		t.Errorf("JSON = %s", raw)
	}

	// Empty credentials keep the saved ones.
	got, err = svc.SetReferenceData(ctx, settings.ReferenceData{GeoSource: settings.GeoSourceMaxMind})
	if err != nil {
		t.Fatal(err)
	}
	if got.ReferenceData != want {
		t.Errorf("after keeping credentials = %+v, want %+v", got.ReferenceData, want)
	}

	// The secrets are decrypted after a restart.
	if got := newServiceWithBox(t, store, box).Get().ReferenceData; got != want {
		t.Errorf("reloaded = %+v, want %+v", got, want)
	}
	// With another key, they can't be, and are ignored.
	reloaded := newServiceWithBox(t, store, newBox(t, 2)).Get().ReferenceData
	if reloaded.MaxMindLicenseKey != "" || reloaded.MaxMindAccountID != "123456" {
		t.Errorf("reloaded with another key = %+v", reloaded)
	}
	// A sealed value copied to another key doesn't decrypt.
	store.Set(settings.KeyIPinfoToken, stored[settings.KeyMaxMindLicenseKey])
	if got := newServiceWithBox(t, store, box).Get().ReferenceData.IPinfoToken; got != "" {
		t.Errorf("a copied secret decrypted to %q", got)
	}

	// Choosing another source deletes the credentials of the others, even
	// ones sent along.
	got, err = svc.SetReferenceData(ctx, settings.ReferenceData{
		GeoSource: settings.GeoSourceIPinfo, IPinfoToken: "tok123", MaxMindLicenseKey: "other",
	})
	if err != nil {
		t.Fatal(err)
	}
	want = settings.ReferenceData{GeoSource: settings.GeoSourceIPinfo, IPinfoToken: "tok123"}
	if got.ReferenceData != want {
		t.Errorf("after switching to IPinfo = %+v, want %+v", got.ReferenceData, want)
	}
	if v := store.Values(); v[settings.KeyMaxMindLicenseKey] != `""` || v[settings.KeyMaxMindAccountID] != `""` {
		t.Errorf("stored after switching = %v", v)
	}
	got, err = svc.SetReferenceData(ctx, settings.ReferenceData{
		GeoSource: settings.GeoSourceIP2Location, IP2LocationToken: " Ab12cD34 ", IPinfoToken: "other",
	})
	if err != nil {
		t.Fatal(err)
	}
	want = settings.ReferenceData{GeoSource: settings.GeoSourceIP2Location, IP2LocationToken: "Ab12cD34"}
	if got.ReferenceData != want {
		t.Errorf("after switching to IP2Location = %+v, want %+v", got.ReferenceData, want)
	}
	v := store.Values()
	if v[settings.KeyIPinfoToken] != `""` || strings.Contains(v[settings.KeyIP2LocationToken], "Ab12cD34") ||
		!strings.Contains(v[settings.KeyIP2LocationToken], "sealed") {
		t.Errorf("stored after switching = %v", v)
	}
	if raw, _ := json.Marshal(got); strings.Contains(string(raw), "Ab12cD34") ||
		!strings.Contains(string(raw), `"ip2location_token_set":true`) {
		t.Errorf("JSON = %s", raw)
	}
	if got := newServiceWithBox(t, store, box).Get().ReferenceData; got != want {
		t.Errorf("reloaded = %+v, want %+v", got, want)
	}
	got, err = svc.SetReferenceData(ctx, settings.ReferenceData{GeoSource: settings.GeoSourceDBIPLite})
	if err != nil {
		t.Fatal(err)
	}
	if got.ReferenceData != (settings.ReferenceData{GeoSource: settings.GeoSourceDBIPLite}) {
		t.Errorf("after switching to DB-IP = %+v", got.ReferenceData)
	}
}

func TestReferenceDataFor(t *testing.T) {
	ctx := context.Background()
	svc := newServiceWithBox(t, settingstest.NewStore(), newBox(t, 1))
	if _, err := svc.SetReferenceData(ctx, settings.ReferenceData{GeoSource: settings.GeoSourceIPinfo, IPinfoToken: "saved"}); err != nil {
		t.Fatal(err)
	}

	got, err := svc.ReferenceDataFor(settings.ReferenceData{GeoSource: settings.GeoSourceIPinfo})
	if err != nil || got.IPinfoToken != "saved" {
		t.Errorf("ReferenceDataFor = %+v, %v", got, err)
	}
	got, err = svc.ReferenceDataFor(settings.ReferenceData{GeoSource: settings.GeoSourceIPinfo, IPinfoToken: " new "})
	if err != nil || got.IPinfoToken != "new" {
		t.Errorf("ReferenceDataFor with a new token = %+v, %v", got, err)
	}
	if _, err := svc.ReferenceDataFor(settings.ReferenceData{GeoSource: settings.GeoSourceMaxMind}); err == nil {
		t.Error("ReferenceDataFor accepted MaxMind without credentials")
	}
	// Nothing was saved.
	if svc.Get().ReferenceData.IPinfoToken != "saved" {
		t.Error("ReferenceDataFor changed the settings")
	}
}

func TestSecretsNeedAnEncryptionKey(t *testing.T) {
	svc := newService(t, settingstest.NewStore())
	_, err := svc.SetReferenceData(context.Background(), settings.ReferenceData{GeoSource: settings.GeoSourceIPinfo, IPinfoToken: "tok"})
	if err == nil || !strings.Contains(err.Error(), "no encryption key") {
		t.Errorf("SetReferenceData without a box = %v", err)
	}
	if svc.Get().ReferenceData.GeoSource != settings.GeoSourceDBIPLite {
		t.Error("the change was kept")
	}
}
