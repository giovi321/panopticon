// Package probe runs Panopticon's own reachability checks: TCP connect,
// HTTP(S) GET and TLS certificate expiry. Results become observations on the
// node, and a node whose probes say down is marked offline in the state so the
// availability rule and the folding work as for any other source.
//
// There is no raw ICMP. The container runs as nonroot without NET_RAW, so
// "ping" is a TCP connect to a port the host answers on (22 by default).
package probe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// Dialer opens connections; tests replace it.
type Dialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

const maxBody = 1 << 20

type checkType string

const (
	typeTCP  checkType = "tcp"
	typeHTTP checkType = "http"
	typeTLS  checkType = "tls"
)

// Spec is one resolved probe.
type Spec struct {
	ID           string
	Node         string
	Type         checkType
	Target       string // host:port for tcp and tls, a URL for http
	Interval     time.Duration
	Timeout      time.Duration
	DownAfter    int
	BackAfter    int
	ExpectStatus int
	Keyword      string
	Insecure     bool
	Affects      bool // decides the node's availability
	FromMap      bool
}

// Result is one run of one probe.
type Result struct {
	OK       bool
	Err      string
	Latency  time.Duration
	CertDays *float64
}

type runner struct {
	dialer Dialer
	tls    *tls.Config // base: RootCAs for tests; may be nil
	now    func() time.Time
}

func (r *runner) run(ctx context.Context, s Spec) Result {
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	start := time.Now()
	var res Result
	switch s.Type {
	case typeTCP:
		res = r.tcp(ctx, s)
	case typeHTTP:
		res = r.http(ctx, s)
	case typeTLS:
		res = r.certificate(ctx, s)
	default:
		res = Result{Err: "unknown type " + string(s.Type)}
	}
	res.Latency = time.Since(start)
	return res
}

func (r *runner) tcp(ctx context.Context, s Spec) Result {
	c, err := r.dialer.DialContext(ctx, "tcp", s.Target)
	if err != nil {
		return Result{Err: err.Error()}
	}
	c.Close()
	return Result{OK: true}
}

func (r *runner) tlsConfig(insecure bool, serverName string) *tls.Config {
	var c *tls.Config
	if r.tls != nil {
		c = r.tls.Clone()
	} else {
		c = &tls.Config{}
	}
	c.InsecureSkipVerify = insecure
	if serverName != "" {
		c.ServerName = serverName
	}
	return c
}

func (r *runner) http(ctx context.Context, s Spec) Result {
	tr := &http.Transport{
		DialContext:       r.dialer.DialContext,
		TLSClientConfig:   r.tlsConfig(s.Insecure, ""),
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.Target, nil)
	if err != nil {
		return Result{Err: err.Error()}
	}
	req.Header.Set("User-Agent", "panopticon-probe")
	resp, err := client.Do(req)
	if err != nil {
		return Result{Err: err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode != s.ExpectStatus {
		return Result{Err: fmt.Sprintf("status %d, expected %d", resp.StatusCode, s.ExpectStatus)}
	}
	if s.Keyword != "" {
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		if err != nil {
			return Result{Err: err.Error()}
		}
		if !strings.Contains(string(body), s.Keyword) {
			return Result{Err: "keyword not in the response body"}
		}
	}
	return Result{OK: true}
}

// certificate reads the leaf certificate's expiry. It handshakes without
// verifying, so an expired certificate still reports its (negative) days, and
// then verifies the chain itself unless the probe is insecure.
func (r *runner) certificate(ctx context.Context, s Spec) Result {
	host, _, err := net.SplitHostPort(s.Target)
	if err != nil {
		return Result{Err: err.Error()}
	}
	conn, err := r.dialer.DialContext(ctx, "tcp", s.Target)
	if err != nil {
		return Result{Err: err.Error()}
	}
	defer conn.Close()
	cfg := r.tlsConfig(true, host)
	tc := tls.Client(conn, cfg)
	if err := tc.HandshakeContext(ctx); err != nil {
		return Result{Err: err.Error()}
	}
	certs := tc.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return Result{Err: "no certificate presented"}
	}
	now := r.now()
	days := certs[0].NotAfter.Sub(now).Hours() / 24
	res := Result{CertDays: &days}
	if !s.Insecure {
		opts := x509.VerifyOptions{DNSName: host, CurrentTime: now, Intermediates: x509.NewCertPool()}
		if r.tls != nil {
			opts.Roots = r.tls.RootCAs
		}
		for _, c := range certs[1:] {
			opts.Intermediates.AddCert(c)
		}
		if _, err := certs[0].Verify(opts); err != nil {
			res.Err = err.Error()
			return res
		}
	}
	res.OK = true
	return res
}
