package probe

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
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
	garbage := serveTCP(t, func(c net.Conn) {
		c.Read(make([]byte, 1024))
		c.Write([]byte("hello\r\n\r\n"))
	})
	h := func(url string) Spec { return Spec{Type: typeHTTP, Target: url, ExpectStatus: 200} }

	wantClass(t, "404", h(notFound.URL), Answered)
	wantClass(t, "closed port", h("http://"+closedPort(t)+"/"), NoAnswer)
	wantClass(t, "closed without a reply", h("http://"+serveTCP(t, nil)+"/"), NoAnswer)
	wantClass(t, "untrusted certificate", h(selfSigned.URL), NoAnswer)
	wantClass(t, "no TLS on the port", h("https://"+serveTCP(t, nil)+"/"), NoAnswer)
	wantClass(t, "plain HTTP on an https URL", h(strings.Replace(notFound.URL, "http:", "https:", 1)), NoAnswer)
	s := h("http://" + silent + "/")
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
	for name, s := range map[string]Spec{
		"tcp":  {Type: typeTCP, Target: "nosuch.invalid:22"},
		"http": {Type: typeHTTP, Target: "http://nosuch.invalid/", ExpectStatus: 200},
		"tls":  {Type: typeTLS, Target: "nosuch.invalid:443"},
		"dns":  dnsCheck(addr, "A", failingName),
	} {
		res := Healthy(classOf(t, s), true)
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
