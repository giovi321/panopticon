package probe

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/config"
)

func realRunner(now time.Time, roots *x509.CertPool) *runner {
	r := &runner{dialer: &net.Dialer{}, now: func() time.Time { return now }}
	if roots != nil {
		r.tls = &tls.Config{RootCAs: roots}
	}
	return r
}

func TestTCPAgainstListenerOpenedAndClosed(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	r := realRunner(time.Now(), nil)
	sp := Spec{Type: typeTCP, Target: addr, Timeout: time.Second}
	if res := r.run(context.Background(), sp); !res.OK {
		t.Fatalf("open listener: %+v", res)
	}
	ln.Close()
	if res := r.run(context.Background(), sp); res.OK || res.Err == "" {
		t.Fatalf("closed listener answered: %+v", res)
	}
}

func TestHTTPStatusKeywordAndTimeout(t *testing.T) {
	release := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("status: all fine")) })
	mux.HandleFunc("/503", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) })
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	defer close(release)
	r := realRunner(time.Now(), nil)
	run := func(path, keyword string, status int, timeout time.Duration) Result {
		return r.run(context.Background(), Spec{Type: typeHTTP, Target: srv.URL + path, ExpectStatus: status, Keyword: keyword, Timeout: timeout})
	}
	if res := run("/ok", "", 200, time.Second); !res.OK {
		t.Errorf("200: %+v", res)
	}
	if res := run("/ok", "all fine", 200, time.Second); !res.OK {
		t.Errorf("keyword present: %+v", res)
	}
	if res := run("/ok", "missing", 200, time.Second); res.OK || !strings.Contains(res.Err, "keyword") {
		t.Errorf("keyword absent: %+v", res)
	}
	if res := run("/503", "", 200, time.Second); res.OK || !strings.Contains(res.Err, "503") {
		t.Errorf("wrong status: %+v", res)
	}
	if res := run("/503", "", 503, time.Second); !res.OK {
		t.Errorf("expected 503: %+v", res)
	}
	start := time.Now()
	if res := run("/slow", "", 200, 80*time.Millisecond); res.OK {
		t.Errorf("timeout passed: %+v", res)
	}
	if time.Since(start) > 3*time.Second {
		t.Error("timeout did not cut the request")
	}
}

// shortLivedCert makes a self-signed certificate for 127.0.0.1 valid from
// notBefore to notAfter.
func shortLivedCert(t *testing.T, notBefore, notAfter time.Time) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "probe test"},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pool
}

func tlsServer(t *testing.T, c tls.Certificate) *httptest.Server {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("hello")) }))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{c}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func TestCertificateExpiryDays(t *testing.T) {
	now := time.Now()
	c, pool := shortLivedCert(t, now.Add(-time.Hour), now.Add(36*time.Hour))
	srv := tlsServer(t, c)
	addr := srv.Listener.Addr().String()
	r := realRunner(now, pool)
	res := r.run(context.Background(), Spec{Type: typeTLS, Target: addr, Timeout: 2 * time.Second})
	if !res.OK || res.CertDays == nil {
		t.Fatalf("valid cert: %+v", res)
	}
	if d := *res.CertDays; d < 1.49 || d > 1.51 {
		t.Errorf("days left %.3f, want about 1.5 (36 h)", d)
	}
	// HTTPS probe verifies against the same root.
	if res := r.run(context.Background(), Spec{Type: typeHTTP, Target: srv.URL, ExpectStatus: 200, Keyword: "hello", Timeout: 2 * time.Second}); !res.OK {
		t.Errorf("https probe: %+v", res)
	}
	// Unknown root: verification fails but the days are still reported.
	res = realRunner(now, nil).run(context.Background(), Spec{Type: typeTLS, Target: addr, Timeout: 2 * time.Second})
	if res.OK || res.CertDays == nil {
		t.Errorf("untrusted cert: %+v", res)
	}
	if res := realRunner(now, nil).run(context.Background(), Spec{Type: typeTLS, Target: addr, Insecure: true, Timeout: 2 * time.Second}); !res.OK {
		t.Errorf("insecure: %+v", res)
	}
}

func TestCertificateExpired(t *testing.T) {
	now := time.Now()
	c, pool := shortLivedCert(t, now.Add(-48*time.Hour), now.Add(-24*time.Hour))
	srv := tlsServer(t, c)
	res := realRunner(now, pool).run(context.Background(), Spec{Type: typeTLS, Target: srv.Listener.Addr().String(), Timeout: 2 * time.Second})
	if res.OK || res.CertDays == nil || *res.CertDays > -0.9 {
		t.Errorf("expired cert: %+v days=%v", res, res.CertDays)
	}
}

func TestRunOnceHTTPDetail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
		w.Write([]byte(strings.Repeat("x", 5000)))
	}))
	defer srv.Close()
	res := RunOnce(context.Background(), config.ProbeCheck{
		ID: "web", Node: "host1", Type: "http", Target: srv.URL, ExpectStatus: 200,
		Timeout: config.Duration{Duration: 2 * time.Second},
	}, Deps{})
	if res.OK || res.Detail == nil || res.Detail.Status != 503 || len(res.Detail.Body) != 2048 {
		t.Fatalf("result %+v detail %+v", res, res.Detail)
	}
	j, err := json.Marshal(res.Detail)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(j), "notAfter") {
		t.Errorf("an http detail has a certificate expiry: %.80s", j)
	}
}

func TestRunOnceExcerptEndsOnWholeCharacter(t *testing.T) {
	// The 2 KiB limit falls inside the three-byte sign.
	head := strings.Repeat("x", maxDetailBody-1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(head + "\u20ac and more"))
	}))
	defer srv.Close()
	for _, keyword := range []string{"", "more"} {
		res := RunOnce(context.Background(), config.ProbeCheck{
			ID: "web", Node: "host1", Type: "http", Target: srv.URL, ExpectStatus: 200, Keyword: keyword,
			Timeout: config.Duration{Duration: 2 * time.Second},
		}, Deps{})
		if !res.OK || res.Detail == nil || res.Detail.Body != head {
			t.Errorf("keyword %q: result %+v, want the excerpt cut before the sign", keyword, res)
		}
	}
}

// A test run without a keyword reads only the excerpt, so a body that never
// ends does not hold it until the timeout.
func TestRunOnceReadsOnlyTheExcerpt(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(strings.Repeat("x", maxDetailBody)))
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	res := RunOnce(context.Background(), config.ProbeCheck{
		ID: "web", Node: "host1", Type: "http", Target: srv.URL, ExpectStatus: 200,
		Timeout: config.Duration{Duration: 10 * time.Second},
	}, Deps{})
	if !res.OK || res.Latency > 5*time.Second {
		t.Errorf("result OK %v after %s", res.OK, res.Latency)
	}
}

func TestRunOnceTLSDetail(t *testing.T) {
	now := time.Now()
	c, pool := shortLivedCert(t, now.Add(-time.Hour), now.Add(36*time.Hour))
	srv := tlsServer(t, c)
	res := RunOnce(context.Background(), config.ProbeCheck{
		ID: "cert", Node: "host1", Type: "tls", Target: srv.Listener.Addr().String(),
		Timeout: config.Duration{Duration: 2 * time.Second},
	}, Deps{TLSConfig: &tls.Config{RootCAs: pool}})
	d := res.Detail
	if !res.OK || d == nil || d.Subject != "CN=probe test" || d.Issuer != "CN=probe test" || !d.NotAfter.Equal(c.Leaf.NotAfter) {
		t.Fatalf("result %+v detail %+v", res, d)
	}
}

// deadlineDialer notes how long the context gave the dial, then fails.
type deadlineDialer struct{ left time.Duration }

func (d *deadlineDialer) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	if at, ok := ctx.Deadline(); ok {
		d.left = time.Until(at)
	}
	return nil, context.DeadlineExceeded
}

func TestRunOnceTimeoutCapped(t *testing.T) {
	d := &deadlineDialer{}
	res := RunOnce(context.Background(), config.ProbeCheck{
		ID: "ssh", Node: "host1", Type: "tcp", Target: "192.0.2.1:22",
		Timeout: config.Duration{Duration: 2 * time.Minute},
	}, Deps{Dialer: d})
	if res.OK || d.left <= 29*time.Second || d.left > 30*time.Second {
		t.Errorf("result %+v, deadline in %s, want 30s", res, d.left)
	}
}

// jsonServer answers every request with the status and body.
func jsonServer(t *testing.T, status int, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func runJSON(url, keyword, path, expect string) Result {
	return realRunner(time.Now(), nil).run(context.Background(), Spec{Type: typeHTTP, Target: url,
		ExpectStatus: 200, Keyword: keyword, JSONPath: path, JSONExpect: expect, Timeout: 5 * time.Second})
}

func TestHTTPJSONPath(t *testing.T) {
	url := jsonServer(t, 200, `{"installed":true,"count":3}`)
	if res := runJSON(url, "", "installed", "true"); !res.OK || res.JSONValue != nil {
		t.Errorf("match: %+v", res)
	}
	if res := runJSON(url, "", "count", ""); !res.OK || res.JSONValue == nil || *res.JSONValue != 3 {
		t.Errorf("number that only has to exist: %+v", res)
	}
	if res := runJSON(url, "", "missing", ""); res.OK || res.Err != "path missing not found" {
		t.Errorf("missing: %+v", res)
	}
	if res := runJSON(jsonServer(t, 200, "<html>"), "", "installed", ""); res.OK || res.Err != "body is not JSON" {
		t.Errorf("html: %+v", res)
	}
	res := RunOnce(context.Background(), config.ProbeCheck{
		ID: "web", Node: "host1", Type: "http", Target: url, ExpectStatus: 200, JSONPath: "count", JSONExpect: "4",
		Timeout: config.Duration{Duration: 2 * time.Second},
	}, Deps{})
	if res.OK || res.Detail == nil || res.Detail.JSONValue == nil || *res.Detail.JSONValue != "3" || res.Detail.Body == "" {
		t.Errorf("test run: %+v detail %+v", res, res.Detail)
	}
}

// An empty string at the path is a value: a test run shows it. A path that does
// not resolve shows none.
func TestHTTPJSONTestRunShowsAnEmptyValue(t *testing.T) {
	url := jsonServer(t, 200, `{"note":""}`)
	for path, want := range map[string]string{"note": `"jsonValue":""`, "missing": ""} {
		res := RunOnce(context.Background(), config.ProbeCheck{
			ID: "web", Node: "host1", Type: "http", Target: url, ExpectStatus: 200, JSONPath: path,
			Timeout: config.Duration{Duration: 2 * time.Second},
		}, Deps{})
		b, err := json.Marshal(res.Detail)
		if err != nil {
			t.Fatal(err)
		}
		if got := string(b); strings.Contains(got, "jsonValue") != (want != "") || !strings.Contains(got, want) {
			t.Errorf("%s: detail %s, want %q", path, got, want)
		}
	}
}

// A test run reads the whole body for the path, not only the excerpt.
func TestHTTPJSONTestRunReadsPastTheExcerpt(t *testing.T) {
	long := strings.Repeat("x", 2*maxDetailBody)
	res := RunOnce(context.Background(), config.ProbeCheck{
		ID: "web", Node: "host1", Type: "http", Target: jsonServer(t, 200, `{"pad":"`+long+`","ok":true}`),
		ExpectStatus: 200, JSONPath: "ok", Timeout: config.Duration{Duration: 2 * time.Second},
	}, Deps{})
	if !res.OK || res.Detail == nil || res.Detail.JSONValue == nil || *res.Detail.JSONValue != "true" || len(res.Detail.Body) != maxDetailBody {
		t.Errorf("result %+v", res)
	}
}

func TestHTTPJSONMismatch(t *testing.T) {
	url := jsonServer(t, 200, `{"installed":false,"long":"`+strings.Repeat("y", 3*maxDetailBody)+`"}`)
	if res := runJSON(url, "", "installed", "true"); res.OK || res.Err != "value false, expected true" {
		t.Errorf("mismatch: %+v", res)
	}
	if res := runJSON(url, "", "long", "y"); res.OK || len(res.Err) > maxDetailBody+64 {
		t.Errorf("long value: OK %v, error of %d bytes", res.OK, len(res.Err))
	}
}

func TestHTTPJSONBodyOverCap(t *testing.T) {
	// {"ok":true,"pad":"…"} of exactly n bytes.
	doc := func(n int) string {
		const head, tail = `{"ok":true,"pad":"`, `"}`
		return head + strings.Repeat("x", n-len(head)-len(tail)) + tail
	}
	if res := runJSON(jsonServer(t, 200, doc(maxBody+10)), "", "ok", "true"); res.OK || res.Err != "body over 1 MiB" {
		t.Errorf("over the cap: OK %v err %q", res.OK, res.Err)
	}
	if res := runJSON(jsonServer(t, 200, doc(maxBody)), "", "ok", "true"); !res.OK {
		t.Errorf("at the cap: OK %v err %q", res.OK, res.Err)
	}
	// The first MiB alone is a whole document; it must not be judged.
	cut := jsonServer(t, 200, `{"ok":true}`+strings.Repeat(" ", maxBody))
	if res := runJSON(cut, "", "ok", "true"); res.OK || res.Err != "body over 1 MiB" {
		t.Errorf("cut document: OK %v err %q", res.OK, res.Err)
	}
	// A keyword alone still searches the first MiB of a larger body.
	if res := runJSON(jsonServer(t, 200, doc(maxBody+10)), "ok", "", ""); !res.OK {
		t.Errorf("keyword alone: OK %v err %q", res.OK, res.Err)
	}
}

func TestHTTPKeywordAndJSONBothMustPass(t *testing.T) {
	url := jsonServer(t, 200, `{"state":"ready","n":5}`)
	if res := runJSON(url, "ready", "state", "ready"); !res.OK {
		t.Errorf("both right: %+v", res)
	}
	if res := runJSON(url, "ready", "state", "down"); res.OK || res.Err != "value ready, expected down" {
		t.Errorf("path wrong: %+v", res)
	}
	res := runJSON(url, "absent", "n", "5")
	if res.OK || res.Err != "keyword not in the response body" || res.JSONValue == nil {
		t.Errorf("keyword wrong: %+v", res)
	}
}

func TestHTTPStatusCheckedFirst(t *testing.T) {
	res := runJSON(jsonServer(t, 500, `{"n":1}`), "", "n", "1")
	if res.OK || res.Err != "status 500, expected 200" || res.JSONValue != nil {
		t.Errorf("result %+v", res)
	}
}

func TestHTTPJSONExpectNumberForms(t *testing.T) {
	url := jsonServer(t, 200, `{"one":1,"k":1000,"s":"1.0"}`)
	for _, c := range []struct {
		path, expect string
		ok           bool
	}{
		{"one", "1.0", true}, {"k", "1e3", true}, {"one", "2.0", false},
		{"s", "1.0", true}, {"s", "1", false},
	} {
		if res := runJSON(url, "", c.path, c.expect); res.OK != c.ok {
			t.Errorf("%s = %s: %+v", c.path, c.expect, res)
		}
	}
}
