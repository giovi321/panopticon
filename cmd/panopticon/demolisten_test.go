package main

import "testing"

// The image listens on :8080; the demo, which keeps sign-in off, binds the
// same port on loopback so the sign-in guard passes.
func TestLoopbackListen(t *testing.T) {
	for in, want := range map[string]string{
		":8080":          "127.0.0.1:8080",
		"0.0.0.0:9000":   "127.0.0.1:9000",
		"[::]:8080":      "127.0.0.1:8080",
		"127.0.0.1:8080": "127.0.0.1:8080",
		"localhost:8080": "localhost:8080",
		"[::1]:8080":     "[::1]:8080",
		"nonsense":       "nonsense",
	} {
		if got := loopbackListen(in); got != want {
			t.Errorf("loopbackListen(%q) = %q, want %q", in, got, want)
		}
	}
}
