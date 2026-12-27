// Package probe runs Panopticon's own reachability checks: TCP connect,
// HTTP(S) GET, TLS certificate expiry and DNS lookups. Results become
// observations on the node, and a node whose probes say down is marked offline
// in the state so the availability rule and the folding work as for any other
// source.
//
// There is no raw ICMP. The container runs as nonroot without NET_RAW, so
// "ping" is a TCP connect to a port the host answers on (22 by default).
package probe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/jsonfield"
)

// Dialer opens connections; tests replace it.
type Dialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

const (
	maxBody        = 1 << 20
	maxDetailBody  = 2 << 10
	maxTestTimeout = 30 * time.Second
)

type checkType string

const (
	typeTCP  checkType = "tcp"
	typeHTTP checkType = "http"
	typeTLS  checkType = "tls"
	typeDNS  checkType = "dns"
)

// Spec is one resolved probe.
type Spec struct {
	ID           string
	Node         string
	Type         checkType
	Target       string // host:port for tcp and tls, a URL for http, a name or address for dns
	Interval     time.Duration
	Timeout      time.Duration
	DownAfter    int
	BackAfter    int
	ExpectStatus int
	Keyword      string
	Insecure     bool
	Affects      bool // decides the node's availability
	FromMap      bool

	Record        string   // dns: the record type
	Resolver      string   // dns: host:port, or empty
	Expect        []string // dns
	JSONPath      string   // http
	JSONExpect    string   // http
	ExpectFailure bool     // healthy only while the target does not answer
}

// Result is one run of one probe.
type Result struct {
	OK        bool
	Err       string
	Latency   time.Duration
	CertDays  *float64
	JSONValue *float64 // http: the number at JSONPath, whether or not it matched
	Detail    *Detail  // filled only by RunOnce

	cause error // dns: the error behind Err
	Class Class
	Raw   *Result // the run before Healthy turned it round; nil without expect_failure
	what  string  // what answered, for Healthy
}

// Detail is what a single test run shows beyond the verdict.
type Detail struct {
	Status    int       `json:"status,omitempty"`    // http
	Body      string    `json:"body,omitempty"`      // http, first 2 KiB
	JSONValue string    `json:"jsonValue,omitempty"` // http, the value at JSONPath, first 2 KiB
	Subject   string    `json:"subject,omitempty"`   // tls
	Issuer    string    `json:"issuer,omitempty"`    // tls
	NotAfter  time.Time `json:"notAfter,omitzero"`   // tls
	Answers   []string  `json:"answers,omitempty"`   // dns
}

// Ref names the check as node/id.
func (s Spec) Ref() string { return s.Node + "/" + s.ID }

// TypeOf is the check's type as text.
func TypeOf(s Spec) string { return string(s.Type) }

type runner struct {
	dialer Dialer
	tls    *tls.Config // base: RootCAs for tests; may be nil
	now    func() time.Time
	detail bool // fill Result.Detail
}

// RunOnce runs one check now, without writing anything. c must have passed
// config.ValidateProbeCheck. The timeout is capped at 30 s. The result is the
// one Healthy gives.
func RunOnce(ctx context.Context, c config.ProbeCheck, d Deps) Result {
	if d.Dialer == nil {
		d.Dialer = &net.Dialer{}
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	s := specOf(c)
	s.Timeout = min(s.Timeout, maxTestTimeout)
	r := &runner{dialer: d.Dialer, tls: d.TLSConfig, now: d.Now, detail: true}
	return Healthy(r.run(ctx, s), s.ExpectFailure)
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
	case typeDNS:
		res = r.dns(ctx, s)
	default:
		res = Result{Err: "unknown type " + string(s.Type), Class: CannotTell}
	}
	res.Latency = time.Since(start)
	return res
}

func (r *runner) tcp(ctx context.Context, s Spec) Result {
	c, err := r.dialer.DialContext(ctx, "tcp", s.Target)
	if err != nil {
		return Result{Err: err.Error(), Class: classify(err)}
	}
	c.Close()
	return Result{OK: true, Class: Answered, what: "connection opened"}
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
	// replied: bytes came back, from the target or from where it redirects to.
	// The transport may still call these after Do has returned.
	// resolving: a name lookup started and has not succeeded. The transport
	// reports the end of the context in place of the dial's error
	// (golang.org/issue/16049), so the error cannot tell.
	var replied, resolving, noHandshake atomic.Bool
	trace := &httptrace.ClientTrace{
		GotFirstResponseByte: func() { replied.Store(true) },
		DNSStart:             func(httptrace.DNSStartInfo) { resolving.Store(true) },
		DNSDone: func(i httptrace.DNSDoneInfo) {
			if i.Err == nil {
				resolving.Store(false)
			}
		},
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			if err != nil {
				noHandshake.Store(true)
			}
		},
	}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, s.Target, nil)
	if err != nil {
		return Result{Err: err.Error(), Class: CannotTell}
	}
	req.Header.Set("User-Agent", "panopticon-probe")
	resp, err := client.Do(req)
	if err != nil {
		res := Result{Err: err.Error()}
		switch {
		case replied.Load():
			res.Class, res.what = Answered, "a reply"
		case resolving.Load():
			res.Class = CannotTell
		case repliedTLS(err):
			res.Class, res.what = Answered, "a reply"
		// A handshake cut off or closed, in any of the other ways it fails,
		// many of which have no type of their own.
		case noHandshake.Load():
			res.Class = NoAnswer
		default:
			res.Class = classify(err)
		}
		return res
	}
	defer resp.Body.Close()
	wantStatus := resp.StatusCode == s.ExpectStatus
	var body []byte
	var readErr error
	// The verdict needs the body only for a keyword or a JSON path.
	judged := s.Keyword != "" || s.JSONPath != ""
	switch {
	case wantStatus && judged:
		// One byte more than the cap tells a body over it from one at it.
		body, readErr = io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	case r.detail:
		body, readErr = io.ReadAll(io.LimitReader(resp.Body, maxDetailBody))
	}
	res := Result{Class: Answered, what: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	if r.detail {
		res.Detail = &Detail{Status: resp.StatusCode, Body: excerpt(body)}
	}
	switch {
	case !wantStatus:
		res.Err = fmt.Sprintf("status %d, expected %d", resp.StatusCode, s.ExpectStatus)
	// Without a keyword or a path a scheduled run reads no body, so a read
	// error fails a test run no more than it fails that one.
	case judged && readErr != nil:
		res.Err = readErr.Error()
	default:
		if s.Keyword != "" && !strings.Contains(string(body[:min(len(body), maxBody)]), s.Keyword) {
			res.Err = "keyword not in the response body"
		}
		// The path is read after a failed keyword too, for its number; the
		// keyword's error stays.
		if s.JSONPath != "" {
			if err := assertJSON(s, body, &res); err != nil && res.Err == "" {
				res.Err = err.Error()
			}
		}
		res.OK = res.Err == ""
	}
	return res
}

// assertJSON looks JSONPath up in the body, records what is there and compares
// it with JSONExpect, if set. A body over the cap is not parsed.
func assertJSON(s Spec, body []byte, res *Result) error {
	if len(body) > maxBody {
		return errors.New("body over 1 MiB")
	}
	path, err := jsonfield.Parse(s.JSONPath)
	if err != nil {
		return err
	}
	v, err := path.Lookup(body)
	if err != nil {
		return err
	}
	res.JSONValue = v.Num
	if res.Detail != nil {
		res.Detail.JSONValue = excerpt([]byte(v.Text))
	}
	want := s.JSONExpect
	// A number is compared in the same form on both sides: 1.0 matches 1. A
	// string stays as it is.
	if v.Num != nil {
		if n, ok := jsonfield.NumberText(want); ok {
			want = n
		}
	}
	if s.JSONExpect != "" && v.Text != want {
		return fmt.Errorf("value %s, expected %s", excerpt([]byte(v.Text)), s.JSONExpect)
	}
	return nil
}

// excerpt is the start of a body, at most maxDetailBody bytes, without a
// character cut in half at the end.
func excerpt(b []byte) string {
	b = b[:min(len(b), maxDetailBody)]
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				b = b[:i]
			}
			break
		}
	}
	return string(b)
}

// certificate reads the leaf certificate's expiry. It handshakes without
// verifying, so an expired certificate still reports its (negative) days, and
// then verifies the chain itself unless the probe is insecure.
func (r *runner) certificate(ctx context.Context, s Spec) Result {
	host, _, err := net.SplitHostPort(s.Target)
	if err != nil {
		return Result{Err: err.Error(), Class: CannotTell}
	}
	conn, err := r.dialer.DialContext(ctx, "tcp", s.Target)
	if err != nil {
		return Result{Err: err.Error(), Class: classify(err)}
	}
	defer conn.Close()
	cfg := r.tlsConfig(true, host)
	tc := tls.Client(conn, cfg)
	if err := tc.HandshakeContext(ctx); err != nil {
		if repliedTLS(err) {
			return Result{Err: err.Error(), Class: Answered, what: "a reply"}
		}
		return Result{Err: err.Error(), Class: NoAnswer}
	}
	certs := tc.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return Result{Err: "no certificate presented", Class: Answered, what: "TLS handshake"}
	}
	now := r.now()
	days := certs[0].NotAfter.Sub(now).Hours() / 24
	res := Result{CertDays: &days, Class: Answered, what: "TLS handshake"}
	if r.detail {
		res.Detail = &Detail{Subject: certs[0].Subject.String(), Issuer: certs[0].Issuer.String(), NotAfter: certs[0].NotAfter}
	}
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
