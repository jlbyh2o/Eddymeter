package main

import "testing"

func TestHealthURL(t *testing.T) {
	tests := map[string]string{
		":8443":          "https://127.0.0.1:8443/api/health",
		"0.0.0.0:8443":   "https://127.0.0.1:8443/api/health",
		"[::]:8443":      "https://127.0.0.1:8443/api/health",
		"127.0.0.1:9000": "https://127.0.0.1:9000/api/health",
		"[::1]:9000":     "https://[::1]:9000/api/health",
	}
	for addr, want := range tests {
		got, err := healthURL(addr)
		if err != nil {
			t.Errorf("healthURL(%q): %v", addr, err)
			continue
		}
		if got != want {
			t.Errorf("healthURL(%q) = %q, want %q", addr, got, want)
		}
	}

	if _, err := healthURL("no-port"); err == nil {
		t.Error("healthURL(no-port) succeeded, want an error")
	}
}
