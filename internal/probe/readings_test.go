package probe_test

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/probe"
	"github.com/giovi321/panopticon/internal/state"
)

// readingsFx ticks one check against a real server, without the fake dialer.
func readingsFx(t *testing.T, yaml string) *fx {
	t.Helper()
	f := &fx{t: t, now: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)}
	f.st = state.New(f.clock, 5*time.Minute)
	f.s = probe.New(loadCfg(t, yaml), probe.Deps{State: f.st, Now: f.clock,
		Jitter: func(time.Duration) time.Duration { return 0 }})
	f.host("host1", "")
	f.s.Tick(context.Background())
	return f
}

// A JSON value that stops being a number is removed. A run that never read
// the body (wrong status, no connection) keeps the last number.
func TestJSONValueDroppedWhenNoLongerANumber(t *testing.T) {
	var mode atomic.Value
	mode.Store("num")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load().(string) {
		case "num":
			w.Write([]byte(`{"n":42}`))
		case "text":
			w.Write([]byte(`{"n":"busy"}`))
		case "missing":
			w.Write([]byte(`{"m":1}`))
		case "503":
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	f := readingsFx(t, `  checks:
    - {id: web, node: host1, type: http, target: "`+srv.URL+`", json_path: "n", interval: 15s}
`)
	step := func(m, want string) {
		t.Helper()
		if m != "" {
			mode.Store(m)
		}
		f.advance(15 * time.Second)
		if got := f.item("host1", "probe/web/json_value"); got != want {
			t.Errorf("after %q: json_value = %s, want %s", m, got, want)
		}
	}
	if got := f.item("host1", "probe/web/json_value"); got != "42" {
		t.Fatalf("first run: json_value = %s, want 42", got)
	}
	step("503", "42")
	step("text", "<none>")
	step("num", "42")
	step("missing", "<none>")
	step("num", "42")
	srv.Close()
	step("", "42")
}

// Certificate days are removed when the target answers without a
// certificate, and kept when it does not answer at all.
func TestCertDaysDroppedWhenAnsweredWithoutCertificate(t *testing.T) {
	tlsSrv := httptest.NewTLSServer(http.NotFoundHandler())
	cfg := tlsSrv.TLS.Clone()
	tlsSrv.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var plain atomic.Bool
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				c.SetDeadline(time.Now().Add(2 * time.Second))
				if plain.Load() {
					// Read the ClientHello first: closing with it unread
					// resets the connection before the reply arrives.
					buf := make([]byte, 4096)
					c.Read(buf)
					c.Write([]byte("hello\n"))
					time.Sleep(100 * time.Millisecond)
					return
				}
				tls.Server(c, cfg).Handshake()
			}(c)
		}
	}()
	f := readingsFx(t, `  checks:
    - {id: cert, node: host1, type: tls, target: "`+ln.Addr().String()+`", insecure: true, interval: 15s}
`)
	if got := f.item("host1", "probe/cert/cert_days"); got == "<none>" {
		t.Fatalf("first run: no cert_days")
	}
	plain.Store(true)
	f.advance(15 * time.Second)
	if got := f.item("host1", "probe/cert/cert_days"); got != "<none>" {
		t.Errorf("answered without TLS: cert_days = %s, want it removed", got)
	}
	plain.Store(false)
	f.advance(15 * time.Second)
	kept := f.item("host1", "probe/cert/cert_days")
	if kept == "<none>" {
		t.Fatalf("TLS again: no cert_days")
	}
	ln.Close()
	f.advance(15 * time.Second)
	if got := f.item("host1", "probe/cert/cert_days"); got != kept {
		t.Errorf("no answer: cert_days = %s, want the last value %s kept", got, kept)
	}
}
