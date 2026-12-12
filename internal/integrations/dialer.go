package integrations

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Limits of the guarded clients.
const (
	// MaxBody caps an HTTP response body.
	MaxBody = 4 << 20
	// MaxMessage caps a websocket message (Home Assistant registries are
	// large); the websocket client enforces it.
	MaxMessage = 16 << 20
	// RequestTimeout is the default timeout of one HTTP request.
	RequestTimeout = 15 * time.Second
	// DialTimeout bounds one connect.
	DialTimeout = 5 * time.Second
	// MaxRedirects is how many same-host redirects a request follows.
	MaxRedirects = 3
)

// DefaultAllowNetworks is network.allow when the config does not set it: the
// private ranges.
var DefaultAllowNetworks = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7"}

// ErrRefused is returned for an address the guard does not allow.
var ErrRefused = errors.New("address not allowed for integrations")

// Resolver looks up a host name; net.DefaultResolver satisfies it and
// tests replace it.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Guard decides which addresses an instance may reach. An address is
// allowed when it is in Allow (network.allow) or in the
// instance's own list, except that loopback, link-local, unspecified and
// multicast addresses, the host's own addresses and the default gateway
// (the Docker bridge in a container) are allowed only when the instance
// lists them itself.
type Guard struct {
	// Allow is network.allow. Set it before the guard is shared; SetAllow
	// replaces it while checks run.
	Allow []netip.Prefix
	// Own are this host's addresses and its gateway.
	Own map[netip.Addr]bool
	// Resolver resolves host names; net.DefaultResolver when nil.
	Resolver Resolver
	// Dialer opens the connection to a checked address; a net.Dialer when
	// nil. Tests replace it.
	Dialer func(ctx context.Context, network, address string) (net.Conn, error)

	mu   sync.RWMutex
	live []netip.Prefix // set by SetAllow; replaces Allow
	set  bool
}

// SetAllow replaces the allowlist. Checks that run at the same time see the
// old or the new list, never a mix; connections already open stay.
func (g *Guard) SetAllow(allow []netip.Prefix) {
	g.mu.Lock()
	g.live, g.set = append([]netip.Prefix(nil), allow...), true
	g.mu.Unlock()
}

func (g *Guard) allowed() []netip.Prefix {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.set {
		return g.live
	}
	return g.Allow
}

// ParsePrefixes reads a list of CIDRs.
func ParsePrefixes(list []string) ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(list))
	for _, c := range list {
		p, err := netip.ParsePrefix(strings.TrimSpace(c))
		if err != nil {
			return nil, fmt.Errorf("%q is not a CIDR like 198.51.100.0/24", c)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// OwnAddresses lists this host's interface addresses and, on Linux, its
// default gateways, for Guard.Own.
func OwnAddresses() map[netip.Addr]bool {
	out := map[netip.Addr]bool{}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil {
				out[p.Addr().Unmap()] = true
			}
		}
	}
	for _, g := range defaultGateways() {
		out[g] = true
	}
	return out
}

// special reports addresses that need an explicit per-instance entry.
func (g *Guard) special(a netip.Addr) bool {
	return a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsUnspecified() ||
		a.IsMulticast() || a.IsInterfaceLocalMulticast() || g.Own[a]
}

// Check reports whether an instance with its own list extra may reach a.
func (g *Guard) Check(a netip.Addr, extra []netip.Prefix) error {
	a = a.Unmap()
	for _, p := range extra {
		if p.Contains(a) {
			return nil
		}
	}
	if g.special(a) {
		return fmt.Errorf("%w: %s is loopback, link-local or this host; list it in the instance's allow_networks to reach it", ErrRefused, a)
	}
	for _, p := range g.allowed() {
		if p.Contains(a) {
			return nil
		}
	}
	return fmt.Errorf("%w: %s is outside network.allow", ErrRefused, a)
}

// DialFunc returns a dial function for an instance. A host name is
// resolved once and the checked address itself is dialled, so a DNS answer
// that changes between check and connect (rebinding) cannot reach another
// address; the dialer's Control hook checks again on the socket.
func (g *Guard) DialFunc(extra []netip.Prefix) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		var addrs []netip.Addr
		if a, err := netip.ParseAddr(host); err == nil {
			addrs = []netip.Addr{a}
		} else {
			r := g.Resolver
			if r == nil {
				r = net.DefaultResolver
			}
			lctx, cancel := context.WithTimeout(ctx, DialTimeout)
			addrs, err = r.LookupNetIP(lctx, "ip", host)
			cancel()
			if err != nil {
				return nil, err
			}
		}
		var refused error
		for _, a := range addrs {
			if err := g.Check(a, extra); err != nil {
				refused = err
				continue
			}
			target := net.JoinHostPort(a.Unmap().String(), port)
			if g.Dialer != nil {
				return g.Dialer(ctx, network, target)
			}
			d := &net.Dialer{Timeout: DialTimeout, Control: func(_, addr string, _ syscall.RawConn) error {
				ap, err := netip.ParseAddrPort(addr)
				if err != nil {
					return err
				}
				return g.Check(ap.Addr(), extra)
			}}
			return d.DialContext(ctx, network, target)
		}
		if refused == nil {
			refused = fmt.Errorf("%s: no address", host)
		}
		return nil, refused
	}
}

// TLSOptions are an instance's TLS settings.
type TLSOptions struct {
	// Insecure switches verification off; the UI shows it as a warning.
	Insecure bool
	// CAPEM is an extra CA in PEM, for an internal CA.
	CAPEM []byte
	// PinSHA256 is the hex SHA-256 of the server's leaf certificate, for a
	// self-signed one; verification then checks the pin only.
	PinSHA256 string
}

// Config is the tls.Config of the options, for clients that are not HTTP
// (a websocket).
func (o TLSOptions) Config() (*tls.Config, error) { return o.config() }

func (o TLSOptions) config() (*tls.Config, error) {
	c := &tls.Config{MinVersion: tls.VersionTLS12}
	if len(o.CAPEM) > 0 {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(o.CAPEM) {
			return nil, errors.New("ca: no certificate in the PEM")
		}
		c.RootCAs = pool
	}
	if pin := strings.ToLower(strings.ReplaceAll(o.PinSHA256, ":", "")); pin != "" {
		c.InsecureSkipVerify = true
		c.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errors.New("tls: no certificate")
			}
			sum := sha256.Sum256(raw[0])
			if hex.EncodeToString(sum[:]) != pin {
				return errors.New("tls: certificate does not match the pinned SHA-256")
			}
			return nil
		}
	} else if o.Insecure {
		c.InsecureSkipVerify = true
	}
	return c, nil
}

// HTTPClient builds a guarded client: dials through dial, no proxy,
// redirects only to the same host and at most MaxRedirects, bodies capped
// at MaxBody, RequestTimeout per request.
func HTTPClient(dial func(ctx context.Context, network, address string) (net.Conn, error), o TLSOptions) *http.Client {
	tc, err := o.config()
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           dial,
		TLSClientConfig:       tc,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: RequestTimeout,
		MaxIdleConns:          8,
		IdleConnTimeout:       90 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	var rt http.RoundTripper = capped{tr}
	if err != nil {
		rt = failing{err}
	}
	return &http.Client{
		Transport: rt,
		Timeout:   RequestTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > MaxRedirects {
				return fmt.Errorf("more than %d redirects", MaxRedirects)
			}
			if !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
				return fmt.Errorf("%w: redirect from %s to another host %s", ErrRefused, via[0].URL.Host, req.URL.Host)
			}
			return nil
		},
	}
}

type failing struct{ err error }

func (f failing) RoundTrip(*http.Request) (*http.Response, error) { return nil, f.err }

// capped caps every response body at MaxBody.
type capped struct{ rt http.RoundTripper }

// ErrTooLarge is returned by a body read past MaxBody.
var ErrTooLarge = fmt.Errorf("response larger than %d MiB", MaxBody>>20)

func (c capped) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := c.rt.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	if resp.ContentLength > MaxBody {
		resp.Body.Close()
		return nil, ErrTooLarge
	}
	resp.Body = &capBody{rc: resp.Body, left: MaxBody}
	return resp, nil
}

type capBody struct {
	rc   io.ReadCloser
	left int64
}

func (b *capBody) Read(p []byte) (int, error) {
	if b.left <= 0 {
		// One byte more tells a body of exactly MaxBody from a longer one.
		var one [1]byte
		if n, _ := b.rc.Read(one[:]); n > 0 {
			return 0, ErrTooLarge
		}
		return 0, io.EOF
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.rc.Read(p)
	b.left -= int64(n)
	return n, err
}

func (b *capBody) Close() error { return b.rc.Close() }
