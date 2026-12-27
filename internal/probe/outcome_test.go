package probe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/config"
)

// closedPort is an address nothing listens on.
func closedPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

// serveTCP accepts connections and hands each to handle, then closes it.
func serveTCP(t *testing.T, handle func(net.Conn)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				if handle != nil {
					handle(c)
				}
			}()
		}
	}()
	return ln.Addr().String()
}

// alertingTLS answers a handshake without a client certificate with an alert.
// TLS 1.2, where that alert arrives before the handshake ends.
func alertingTLS(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert, MaxVersion: tls.VersionTLS12}
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

// classOf runs one check. The timeout leaves room for a refused connect, which
// takes about two seconds on some systems.
func classOf(t *testing.T, s Spec) Result {
	t.Helper()
	if s.Timeout == 0 {
		s.Timeout = 5 * time.Second
	}
	return realRunner(time.Now(), nil).run(context.Background(), s)
}

func wantClass(t *testing.T, name string, s Spec, want Class) {
	t.Helper()
	if res := classOf(t, s); res.Class != want {
		t.Errorf("%s: class %q (%s), want %q", name, res.Class, res.Err, want)
	}
}

func TestClassTCP(t *testing.T) {
	wantClass(t, "open", Spec{Type: typeTCP, Target: serveTCP(t, nil)}, Answered)
	wantClass(t, "closed", Spec{Type: typeTCP, Target: closedPort(t)}, NoAnswer)
	wantClass(t, "unresolved", Spec{Type: typeTCP, Target: "nosuch.invalid:22"}, CannotTell)
	wantClass(t, "no port", Spec{Type: typeTCP, Target: "host1"}, CannotTell)
}

func TestClassHTTP(t *testing.T) {
	notFound := httptest.NewServer(http.NotFoundHandler())
	defer notFound.Close()
	selfSigned := httptest.NewTLSServer(http.NotFoundHandler())
	defer selfSigned.Close()
	moved := httptest.NewServer(http.RedirectHandler("http://nosuch.invalid/", http.StatusFound))
	defer moved.Close()
	release := make(chan struct{})
	silent := serveTCP(t, func(net.Conn) { <-release })
	defer close(release)
	garbage := replyTo(t, []byte("hello\r\n\r\n"))
	h := func(url string) Spec { return Spec{Type: typeHTTP, Target: url, ExpectStatus: 200} }

	wantClass(t, "404", h(notFound.URL), Answered)
	wantClass(t, "closed port", h("http://"+closedPort(t)+"/"), NoAnswer)
	wantClass(t, "closed without a reply", h("http://"+serveTCP(t, nil)+"/"), NoAnswer)
	// A certificate that fails the check, or no TLS at all, is still a reply.
	wantClass(t, "untrusted certificate", h(selfSigned.URL), Answered)
	wantClass(t, "plain HTTP on an https URL", h(strings.Replace(notFound.URL, "http:", "https:", 1)), Answered)
	wantClass(t, "not TLS on an https URL", h("https://"+garbage+"/"), Answered)
	roots := x509.NewCertPool()
	roots.AddCert(selfSigned.Certificate())
	other := h(strings.Replace(selfSigned.URL, "127.0.0.1", "localhost", 1))
	other.Timeout = 5 * time.Second
	if res := realRunner(time.Now(), roots).run(context.Background(), other); res.Class != Answered {
		t.Errorf("certificate for another name: class %q (%s)", res.Class, res.Err)
	}
	alert := h(alertingTLS(t).URL)
	alert.Insecure = true
	wantClass(t, "TLS alert", alert, Answered)
	wantClass(t, "closed during the handshake", h("https://"+serveTCP(t, nil)+"/"), NoAnswer)
	s := h("https://" + silent + "/")
	s.Timeout = 300 * time.Millisecond
	wantClass(t, "no handshake in time", s, NoAnswer)
	s = h("http://" + silent + "/")
	s.Timeout = 300 * time.Millisecond
	wantClass(t, "no reply in time", s, NoAnswer)
	wantClass(t, "redirect to nowhere", h(moved.URL), Answered)
	wantClass(t, "not HTTP", h("http://"+garbage+"/"), Answered)
	wantClass(t, "unresolved", h("http://nosuch.invalid/"), CannotTell)
	wantClass(t, "invalid URL", h("http://[::1"), CannotTell)
	wantClass(t, "unknown scheme", h("gopher://host1.example.org/"), CannotTell)

	s = h(notFound.URL)
	s.JSONPath = "a"
	s.ExpectStatus = 404
	wantClass(t, "JSON mismatch", s, Answered)
}

func TestClassTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	wantClass(t, "handshake", Spec{Type: typeTLS, Target: addr, Insecure: true}, Answered)
	// The handshake completed; the chain is judged afterwards.
	wantClass(t, "untrusted certificate", Spec{Type: typeTLS, Target: addr}, Answered)
	wantClass(t, "TLS alert", Spec{Type: typeTLS, Target: alertingTLS(t).Listener.Addr().String()}, Answered)
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	wantClass(t, "not TLS", Spec{Type: typeTLS, Target: plain.Listener.Addr().String()}, Answered)
	release := make(chan struct{})
	silent := serveTCP(t, func(net.Conn) { <-release })
	defer close(release)
	wantClass(t, "no handshake in time", Spec{Type: typeTLS, Target: silent, Timeout: 300 * time.Millisecond}, NoAnswer)
	wantClass(t, "closes", Spec{Type: typeTLS, Target: serveTCP(t, nil)}, NoAnswer)
	wantClass(t, "closed port", Spec{Type: typeTLS, Target: closedPort(t)}, NoAnswer)
	wantClass(t, "unresolved", Spec{Type: typeTLS, Target: "nosuch.invalid:443"}, CannotTell)
}

func TestClassDNS(t *testing.T) {
	addr := startDNS(t, testZone())
	wantClass(t, "records", dnsCheck(addr, "A", "host1.example.org"), Answered)
	wantClass(t, "other records", dnsCheck(addr, "A", "host1.example.org", "192.0.2.99"), Answered)
	wantClass(t, "NXDOMAIN", dnsCheck(addr, "A", "missing.example.org"), NoAnswer)
	wantClass(t, "empty answer", dnsCheck(addr, "AAAA", "files.example.org"), NoAnswer)
	wantClass(t, "SERVFAIL", dnsCheck(addr, "A", failingName), CannotTell)
	wantClass(t, "resolver down", dnsCheck(closedPort(t), "A", "host1.example.org"), CannotTell)
}

func TestClassUnknownFailureIsCannotTell(t *testing.T) {
	if c := classify(errors.New("something new")); c != CannotTell {
		t.Errorf("class %q", c)
	}
	// The transport's own words for a close without a reply.
	closed := &url.Error{Op: "Get", URL: "http://host1.example.org/", Err: errors.New("http: server closed idle connection")}
	if c := classify(closed); c != NoAnswer {
		t.Errorf("closed before the request: class %q", c)
	}
}

func TestHealthyWithoutFlagUnchanged(t *testing.T) {
	for _, r := range []Result{
		{OK: true, Class: Answered},
		{Err: "refused", Class: NoAnswer},
		{Err: "lookup failed", Class: CannotTell},
	} {
		if got := Healthy(r, false); got != r {
			t.Errorf("%+v became %+v", r, got)
		}
	}
}

func TestExpectFailureNoAnswerIsHealthyOnce(t *testing.T) {
	got := Healthy(Result{Err: "refused", Class: NoAnswer}, true)
	if !got.OK || got.Err != "" || got.Raw == nil || got.Raw.Err != "refused" || got.Raw.OK {
		t.Errorf("%+v", got)
	}
	unsure := Healthy(Result{Err: "lookup failed", Class: CannotTell}, true)
	if again := Healthy(unsure, true); again != unsure {
		t.Errorf("applied twice: %+v", again)
	}
}

// RunOnce reads a check without the flag as is and one with it the other way
// round.
func TestExpectFailureRunOnce(t *testing.T) {
	c := config.ProbeCheck{ID: "p", Node: "host1", Type: "tcp", Target: serveTCP(t, nil), ExpectFailure: true,
		Timeout: config.Duration{Duration: 5 * time.Second}}
	res := RunOnce(context.Background(), c, Deps{})
	if res.OK || res.Err != "answered: connection opened" || res.Raw == nil || !res.Raw.OK {
		t.Errorf("%+v", res)
	}
}

func TestExpectFailureCannotTellIsUnhealthy(t *testing.T) {
	addr := startDNS(t, testZone())
	// A resolver that never gets through, so a lookup lasts as long as the run.
	stalled := &runner{now: time.Now, dialer: &net.Dialer{Resolver: &net.Resolver{PreferGo: true,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}}}}
	slow := func(typ checkType, target string) Spec {
		return Spec{Type: typ, Target: target, ExpectStatus: 200, Timeout: 300 * time.Millisecond}
	}
	usual := realRunner(time.Now(), nil)
	for name, c := range map[string]struct {
		r *runner
		s Spec
	}{
		"tcp":                  {usual, Spec{Type: typeTCP, Target: "nosuch.invalid:22"}},
		"http":                 {usual, Spec{Type: typeHTTP, Target: "http://nosuch.invalid/", ExpectStatus: 200}},
		"tls":                  {usual, Spec{Type: typeTLS, Target: "nosuch.invalid:443"}},
		"dns":                  {usual, dnsCheck(addr, "A", failingName)},
		"tcp, lookup stalls":   {stalled, slow(typeTCP, "host1.example.org:22")},
		"http, lookup stalls":  {stalled, slow(typeHTTP, "http://host1.example.org/")},
		"https, lookup stalls": {stalled, slow(typeHTTP, "https://host1.example.org/")},
		"tls, lookup stalls":   {stalled, slow(typeTLS, "host1.example.org:443")},
	} {
		if c.s.Timeout == 0 {
			c.s.Timeout = 5 * time.Second
		}
		res := Healthy(c.r.run(context.Background(), c.s), true)
		if res.OK || !strings.HasPrefix(res.Err, "cannot tell: ") || len(res.Err) == len("cannot tell: ") {
			t.Errorf("%s: %+v", name, res)
		}
	}
}

func TestExpectFailureAnsweredText(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer web.Close()
	secure := httptest.NewTLSServer(http.NotFoundHandler())
	defer secure.Close()
	addr := startDNS(t, testZone())
	for want, s := range map[string]Spec{
		"answered: connection opened": {Type: typeTCP, Target: serveTCP(t, nil)},
		"answered: HTTP 200":          {Type: typeHTTP, Target: web.URL, ExpectStatus: 200},
		"answered: TLS handshake":     {Type: typeTLS, Target: secure.Listener.Addr().String()},
		"answered: 2 records":         dnsCheck(addr, "A", "host1.example.org"),
		"answered: 1 record":          dnsCheck(addr, "TXT", "files.example.org"),
	} {
		if res := Healthy(classOf(t, s), true); res.OK || res.Err != want {
			t.Errorf("%s: %+v", want, res)
		}
	}
}

// replyTo reads what a client sends first, answers with b and closes its side.
// It reads on until the client leaves: closing with data unread resets the
// connection, which can lose the reply.
func replyTo(t *testing.T, b []byte) string {
	t.Helper()
	return serveTCP(t, func(c net.Conn) {
		c.Read(make([]byte, 4096))
		c.Write(b)
		c.(*net.TCPConn).CloseWrite()
		io.Copy(io.Discard, c)
	})
}

// A handshake that fails after the target sent something is an answer, however
// the client words the failure.
func TestClassHandshakeFailureAfterBytes(t *testing.T) {
	// A ServerHello for TLS 1.0, below what the client accepts.
	oldHello := append([]byte{0x16, 3, 1, 0, 42, 2, 0, 0, 38, 3, 1}, make([]byte, 32)...)
	oldHello = append(oldHello, 0, 0, 0x2f, 0)
	for _, c := range []struct {
		name  string
		reply []byte
		want  Class
	}{
		{"unsupported protocol version", oldHello, Answered},
		{"oversized record", []byte{0x16, 3, 3, 0xff, 0xff}, Answered},
		{"cut off inside a record", []byte{0x16, 3, 3}, Answered},
		{"closed after the hello", nil, NoAnswer},
	} {
		addr := replyTo(t, c.reply)
		wantClass(t, "tls, "+c.name, Spec{Type: typeTLS, Target: addr}, c.want)
		wantClass(t, "https, "+c.name, Spec{Type: typeHTTP, Target: "https://" + addr + "/", ExpectStatus: 200}, c.want)
	}
}
