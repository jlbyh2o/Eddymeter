package secrets

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestInitCreatesPasswordsOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")

	created, err := Init(dir)
	if err != nil {
		t.Fatalf("first Init: %v", err)
	}
	want := []string{PostgresPasswordFile, ClickHousePasswordFile}
	if !slices.Equal(created, want) {
		t.Fatalf("created %v, want %v", created, want)
	}

	first := map[string]string{}
	for _, name := range want {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if len(data) != 2*passwordBytes {
			t.Errorf("%s has %d characters, want %d", name, len(data), 2*passwordBytes)
		}
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o644 {
			t.Errorf("%s mode %o, want 644", name, perm)
		}
		first[name] = string(data)
	}
	if first[PostgresPasswordFile] == first[ClickHousePasswordFile] {
		t.Error("both passwords are identical")
	}

	created, err = Init(dir)
	if err != nil {
		t.Fatalf("second Init: %v", err)
	}
	if len(created) != 0 {
		t.Errorf("second Init created %v, want nothing", created)
	}
	for _, name := range want {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != first[name] {
			t.Errorf("%s changed on the second Init", name)
		}
	}
}
