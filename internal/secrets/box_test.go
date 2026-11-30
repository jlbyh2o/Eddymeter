package secrets

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func TestBoxRoundTrip(t *testing.T) {
	box, err := LoadOrCreateBox(filepath.Join(t.TempDir(), "data", KeyFile))
	if err != nil {
		t.Fatalf("LoadOrCreateBox: %v", err)
	}
	secret := []byte("JBSWY3DPEHPK3PXP")
	sealed, err := box.Seal(secret, []byte("totp:1"))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if bytes.Contains(sealed, secret) {
		t.Fatal("sealed value contains the plaintext")
	}
	again, err := box.Seal(secret, []byte("totp:1"))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if bytes.Equal(sealed, again) {
		t.Fatal("sealing twice gave the same value; nonces must be random")
	}
	got, err := box.Open(sealed, []byte("totp:1"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !bytes.Equal(got, secret) {
		t.Fatalf("Open = %q, want %q", got, secret)
	}

	if _, err := box.Open(sealed, []byte("totp:2")); !errors.Is(err, ErrDecrypt) {
		t.Errorf("Open with other associated data: err = %v, want ErrDecrypt", err)
	}
	tampered := bytes.Clone(sealed)
	tampered[len(tampered)-1] ^= 1
	if _, err := box.Open(tampered, []byte("totp:1")); !errors.Is(err, ErrDecrypt) {
		t.Errorf("Open tampered: err = %v, want ErrDecrypt", err)
	}
	for _, bad := range [][]byte{nil, {boxVersion}, append([]byte{9}, sealed[1:]...)} {
		if _, err := box.Open(bad, []byte("totp:1")); !errors.Is(err, ErrDecrypt) {
			t.Errorf("Open(%x): err = %v, want ErrDecrypt", bad, err)
		}
	}
}

func TestLoadOrCreateBoxKeepsKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), KeyFile)
	first, err := LoadOrCreateBox(path)
	if err != nil {
		t.Fatalf("first LoadOrCreateBox: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("key file mode = %v, want 0600", info.Mode().Perm())
	}
	sealed, err := first.Seal([]byte("secret"), nil)
	if err != nil {
		t.Fatal(err)
	}

	second, err := LoadOrCreateBox(path)
	if err != nil {
		t.Fatalf("second LoadOrCreateBox: %v", err)
	}
	if got, err := second.Open(sealed, nil); err != nil || string(got) != "secret" {
		t.Fatalf("Open with reloaded key = %q, %v", got, err)
	}

	other, err := LoadOrCreateBox(filepath.Join(t.TempDir(), KeyFile))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Open(sealed, nil); !errors.Is(err, ErrDecrypt) {
		t.Errorf("Open with another key: err = %v, want ErrDecrypt", err)
	}
}

func TestLoadOrCreateBoxConcurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), KeyFile)
	boxes := make([]*Box, 8)
	errs := make([]error, len(boxes))
	var wg sync.WaitGroup
	for i := range boxes {
		wg.Go(func() { boxes[i], errs[i] = LoadOrCreateBox(path) })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("LoadOrCreateBox: %v", err)
		}
	}
	sealed, err := boxes[0].Seal([]byte("secret"), nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, box := range boxes {
		if _, err := box.Open(sealed, nil); err != nil {
			t.Errorf("box %d has a different key: %v", i, err)
		}
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("directory holds %d files, want only the key", len(entries))
	}
}

func TestLoadOrCreateBoxRejectsBadKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), KeyFile)
	if err := os.WriteFile(path, []byte("not a key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateBox(path); err == nil {
		t.Fatal("LoadOrCreateBox accepted a malformed key file")
	}
	if _, err := NewBox(make([]byte, 16)); err == nil {
		t.Fatal("NewBox accepted a 16-byte key")
	}
}
