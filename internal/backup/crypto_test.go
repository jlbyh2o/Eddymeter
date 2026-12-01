package backup

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/settings"
)

const testPassphrase = "correct horse battery"

func sampleData() (*Data, *Secrets) {
	owner := int64(1)
	return &Data{
		Settings: settings.Defaults(),
		Users: []User{{
			ID: 1, Username: "admin", Role: "admin", PasswordHash: "$argon2id$v=19$m=65536,t=3,p=4$c2FsdA$aGFzaA",
			TwoFactor: &TwoFactor{LastStep: 5, RecoveryCodes: []RecoveryCode{{Hash: bytes.Repeat([]byte{1}, 32)}}},
		}},
		Devices: []Device{{
			ID: 3, Address: "192.0.2.1", Name: "edge", Status: "approved",
			Interfaces: []Interface{{IfIndex: 1, Name: "uplink", Role: "wan", RoleSource: "manual"}},
			SNMP:       &DeviceSNMP{Enabled: true, Version: "v2c", Port: 161},
		}},
		SubnetLabels: []SubnetLabel{{ID: 2, Name: "Office", CIDRs: []string{"10.0.20.0/24"}}},
		SavedViews: []SavedView{{
			ID: 4, OwnerID: &owner, Name: "Top hosts",
			State: json.RawMessage(`{"version":1,"search":{"g":"internal.host"}}`),
		}},
	}, &Secrets{
		TOTP: map[int64][]byte{1: bytes.Repeat([]byte{7}, 20)},
		SNMP: map[uint32]SNMPSecrets{3: {Community: "public-ish"}},
		// Reference data credentials.
		IP2LocationToken: "Ab12cD34",
	}
}

func sealSample(t *testing.T) []byte {
	t.Helper()
	data, sec := sampleData()
	raw, err := seal(data, sec, testPassphrase, "1.2.3", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestSealOpen(t *testing.T) {
	raw := sealSample(t)
	if bytes.Contains(raw, []byte("public-ish")) {
		t.Error("the file contains a secret in plaintext")
	}
	if bytes.Contains(raw, []byte("$argon2id$")) {
		t.Error("the file contains a password hash in plaintext")
	}
	h, data, sec, err := open(raw, testPassphrase)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	wantHash := "$argon2id$v=19$m=65536,t=3,p=4$c2FsdA$aGFzaA"
	if got := data.Users[0].PasswordHash; got != wantHash {
		t.Errorf("password hash = %q, want %q", got, wantHash)
	}
	if h.Version != Version || h.EddymeterVersion != "1.2.3" || !h.CreatedAt.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Errorf("header = %+v", h)
	}
	wantData, wantSec := sampleData()
	gotJSON, _ := json.Marshal(data)
	wantJSON, _ := json.Marshal(wantData)
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Errorf("data = %s\nwant %s", gotJSON, wantJSON)
	}
	gotJSON, _ = json.Marshal(sec)
	wantJSON, _ = json.Marshal(wantSec)
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Errorf("secrets = %s\nwant %s", gotJSON, wantJSON)
	}
	if err := validate(data, sec); err != nil {
		t.Errorf("validate: %v", err)
	}
}

func TestOpenWrongPassphrase(t *testing.T) {
	raw := sealSample(t)
	for _, p := range []string{"", "correct horse battery!", strings.Repeat("x", MaxPassphraseLength+1)} {
		if _, _, _, err := open(raw, p); !errors.Is(err, ErrWrongPassphrase) {
			t.Errorf("open with %q: %v, want ErrWrongPassphrase", p, err)
		}
	}
}

// edit decodes a backup file, changes it, and encodes it again.
func edit(t *testing.T, raw []byte, change func(m map[string]any)) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	change(m)
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestOpenTampered(t *testing.T) {
	raw := sealSample(t)
	for name, change := range map[string]func(m map[string]any){
		"role": func(m map[string]any) {
			m["data"].(map[string]any)["users"].([]any)[0].(map[string]any)["role"] = "viewer"
		},
		"created_at":        func(m map[string]any) { m["created_at"] = "2026-01-02T03:04:06Z" },
		"eddymeter_version": func(m map[string]any) { m["eddymeter_version"] = "1.2.4" },
		"secrets":           func(m map[string]any) { m["secrets"] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" },
		"memory": func(m map[string]any) {
			m["encryption"].(map[string]any)["memory_kib"] = float64(1 << 30)
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, _, err := open(edit(t, raw, change), testPassphrase); !errors.Is(err, ErrTampered) {
				t.Errorf("open: %v, want ErrTampered", err)
			}
		})
	}

	// Reformatting the file changes nothing that matters.
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := open(compact.Bytes(), testPassphrase); err != nil {
		t.Errorf("open reformatted: %v", err)
	}
}

// legacyVersionMember is the version member of a legacy backup.
const legacyVersionMember = "flowalyzer_version"

// TestOpenLegacyFormat opens a version 1 backup written before the project
// was renamed, which carries the old name (see legacyFormat).
func TestOpenLegacyFormat(t *testing.T) {
	raw, err := os.ReadFile("testdata/legacy-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	h, data, sec, err := open(raw, testPassphrase)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if h.Version != 1 || h.EddymeterVersion != "1.2.3" || !h.CreatedAt.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Errorf("header = %+v", h)
	}
	if len(data.Users) != 1 || data.Users[0].PasswordHash != "$argon2id$v=19$m=65536,t=3,p=4$c2FsdA$aGFzaA" {
		t.Errorf("users = %+v", data.Users)
	}
	if sec.SNMP[3].Community != "public-ish" {
		t.Errorf("SNMP secrets = %+v", sec.SNMP)
	}

	if _, _, _, err := open(raw, testPassphrase+"!"); !errors.Is(err, ErrWrongPassphrase) {
		t.Errorf("open with a wrong passphrase: %v, want ErrWrongPassphrase", err)
	}
	for name, change := range map[string]func(m map[string]any){
		"version member": func(m map[string]any) { m[legacyVersionMember] = "1.2.4" },
		"format": func(m map[string]any) {
			m["format"] = Format
			m["eddymeter_version"] = m[legacyVersionMember]
			delete(m, legacyVersionMember)
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, _, err := open(edit(t, raw, change), testPassphrase); err == nil {
				t.Error("open of a changed legacy backup succeeded")
			}
		})
	}

	// Only version 1 backups were written with the old name.
	v2 := edit(t, raw, func(m map[string]any) { m["version"] = float64(2) })
	var v *ValidationError
	if _, _, _, err := open(v2, testPassphrase); !errors.As(err, &v) || !strings.Contains(v.Message, "not an Eddymeter configuration backup") {
		t.Errorf("open of a version 2 legacy backup: %v", err)
	}
}

func TestOpenNewerVersion(t *testing.T) {
	raw := edit(t, sealSample(t), func(m map[string]any) { m["version"] = float64(Version + 1) })
	_, _, _, err := open(raw, testPassphrase)
	var v *ValidationError
	if !errors.As(err, &v) || !strings.Contains(v.Message, "newer version of Eddymeter") {
		t.Errorf("open: %v, want a newer-version error", err)
	}
}

func TestOpenNotABackup(t *testing.T) {
	for _, raw := range []string{"", "{}", `{"format":"something-else","version":1}`, "not json", `[1]`} {
		_, _, _, err := open([]byte(raw), testPassphrase)
		var v *ValidationError
		if !errors.As(err, &v) {
			t.Errorf("open(%q): %v, want a ValidationError", raw, err)
		}
	}
	big := make([]byte, MaxFileBytes+1)
	if _, _, _, err := open(big, testPassphrase); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("open of a large file: %v", err)
	}
}

func TestMigrate(t *testing.T) {
	saved := migrations
	t.Cleanup(func() { migrations = saved })
	if _, _, err := migrate(0, nil, nil); err == nil {
		t.Error("migrate from a version without a migration succeeded")
	}
	migrations = map[int]migration{0: func(_, s json.RawMessage) (json.RawMessage, json.RawMessage, error) {
		return json.RawMessage(`{"migrated":true}`), s, nil
	}}
	d, _, err := migrate(0, json.RawMessage(`{}`), json.RawMessage(`{}`))
	if err != nil || string(d) != `{"migrated":true}` {
		t.Errorf("migrate = %s, %v", d, err)
	}
}

func TestCheckPassphrase(t *testing.T) {
	if err := CheckPassphrase("short"); err == nil {
		t.Error("a short passphrase was accepted")
	}
	if err := CheckPassphrase(strings.Repeat("é", MinPassphraseLength)); err != nil {
		t.Errorf("CheckPassphrase: %v", err)
	}
	data, sec := sampleData()
	if _, err := seal(data, sec, "short", "1", time.Now()); err == nil {
		t.Error("seal accepted a short passphrase")
	}
}

func TestValidate(t *testing.T) {
	for name, change := range map[string]func(*Data, *Secrets){
		"no admin":     func(d *Data, _ *Secrets) { d.Users[0].Role = "viewer" },
		"no users":     func(d *Data, _ *Secrets) { d.Users = nil },
		"bad hash":     func(d *Data, _ *Secrets) { d.Users[0].PasswordHash = "plain" },
		"missing totp": func(_ *Data, s *Secrets) { delete(s.TOTP, 1) },
		"stray totp":   func(d *Data, _ *Secrets) { d.Users[0].TwoFactor = nil },
		"duplicate device addr": func(d *Data, _ *Secrets) {
			d.Devices = append(d.Devices, Device{ID: 9, Address: "192.0.2.1", Status: "pending"})
		},
		"approved without name": func(d *Data, _ *Secrets) { d.Devices[0].Name = "" },
		"bad role source":       func(d *Data, _ *Secrets) { d.Devices[0].Interfaces[0].RoleSource = "" },
		"missing community":     func(_ *Data, s *Secrets) { delete(s.SNMP, 3) },
		"stray snmp":            func(d *Data, _ *Secrets) { d.Devices[0].SNMP = nil },
		"bad cidr":              func(d *Data, _ *Secrets) { d.SubnetLabels[0].CIDRs = []string{"nope"} },
		"view owner missing":    func(d *Data, _ *Secrets) { o := int64(42); d.SavedViews[0].OwnerID = &o },
		"view state":            func(d *Data, _ *Secrets) { d.SavedViews[0].State = json.RawMessage(`{"x":1}`) },
		"settings":              func(d *Data, _ *Secrets) { d.Settings.Retention.FlowDays = 0 },
		"key without cert":      func(_ *Data, s *Secrets) { s.TLSPrivateKey = "x" },
		"cert without key":      func(d *Data, _ *Secrets) { d.TLSCertificate = &TLSCertificate{CertificatePEM: "x"} },
	} {
		t.Run(name, func(t *testing.T) {
			data, sec := sampleData()
			change(data, sec)
			var v *ValidationError
			if err := validate(data, sec); !errors.As(err, &v) {
				t.Errorf("validate: %v, want a ValidationError", err)
			}
		})
	}
}
