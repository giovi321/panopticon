package probe

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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
