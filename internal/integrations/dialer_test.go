package integrations

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// stubResolver answers from a list per host; each lookup takes the next
// answer, so a test can rebind a name between two lookups.
type stubResolver struct {
	mu      sync.Mutex
	answers map[string][][]netip.Addr
}

func (r *stubResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	list := r.answers[host]
	if len(list) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	a := list[0]
	if len(list) > 1 {
		r.answers[host] = list[1:]
	}
	return a, nil
}

func addrs(s ...string) []netip.Addr {
	out := make([]netip.Addr, len(s))
	for i, a := range s {
		out[i] = netip.MustParseAddr(a)
	}
	return out
}

func mustPrefixes(t *testing.T, s ...string) []netip.Prefix {
	t.Helper()
	p, err := ParsePrefixes(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGuardCheck(t *testing.T) {
	g := &Guard{Allow: mustPrefixes(t, "198.51.100.0/24", "10.0.0.0/8"), Own: map[netip.Addr]bool{netip.MustParseAddr("192.0.2.200"): true}}
	cases := []struct {
		addr  string
		extra []string
		ok    bool
	}{
		{"198.51.100.20", nil, true},
		{"10.1.2.3", nil, true},
		{"203.0.113.250", nil, false},     // outside allow_networks
		{"203.0.113.7", nil, false},     // public (documentation range)
		{"127.0.0.1", nil, false},       // loopback
		{"::1", nil, false},             // loopback v6
		{"169.254.169.254", nil, false}, // link-local, the metadata address
		{"fe80::1", nil, false},
		{"0.0.0.0", nil, false},
		{"192.0.2.200", nil, false},                          // this host, inside an allowed range
		{"::ffff:127.0.0.1", nil, false},                  // mapped loopback
		{"127.0.0.1", []string{"127.0.0.1/32"}, true},     // listed by the instance
		{"192.0.2.200", []string{"192.0.2.200/32"}, true},       // own address, listed
		{"203.0.113.7", []string{"203.0.113.0/24"}, true}, // instance extends the list
	}
	for _, c := range cases {
		err := g.Check(netip.MustParseAddr(c.addr), mustPrefixes(t, c.extra...))
		if (err == nil) != c.ok {
			t.Errorf("%s with %v: err %v, want ok=%v", c.addr, c.extra, err, c.ok)
		}
		if err != nil && !errors.Is(err, ErrRefused) {
			t.Errorf("%s: error not ErrRefused: %v", c.addr, err)
		}
	}
}

// guardedServer serves h on loopback and returns its port and a guard whose
// resolver maps names onto addresses and whose dialer reaches the server
// whatever address was checked.
func guardedServer(t *testing.T, h http.Handler, answers map[string][][]netip.Addr, allow ...string) (*httptest.Server, *Guard, *[]string) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	var dialled []string
	var mu sync.Mutex
	g := &Guard{
		Allow:    mustPrefixes(t, allow...),
		Resolver: &stubResolver{answers: answers},
		Dialer: func(ctx context.Context, network, address string) (net.Conn, error) {
			mu.Lock()
			dialled = append(dialled, address)
			mu.Unlock()
			var d net.Dialer
			return d.DialContext(ctx, network, srv.Listener.Addr().String())
		},
	}
	return srv, g, &dialled
}

func port(srv *httptest.Server) string {
	_, p, _ := net.SplitHostPort(srv.Listener.Addr().String())
	return p
}

func TestHTTPClientAllowedAndRefused(t *testing.T) {
	srv, g, dialled := guardedServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "hello") }),
		map[string][][]netip.Addr{
			"ha.lan":    {addrs("198.51.100.20")},
			"public.ex": {addrs("203.0.113.9")},
			"loop.lan":  {addrs("127.0.0.1")},
			"mixed.lan": {addrs("203.0.113.9", "198.51.100.30")},
		}, "198.51.100.0/24")
	c := HTTPClient(g.DialFunc(nil), TLSOptions{})
	resp, err := c.Get("http://ha.lan:" + port(srv) + "/")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "hello" {
		t.Fatalf("body %q", b)
	}
	if (*dialled)[0] != "198.51.100.20:"+port(srv) {
		t.Fatalf("dialled %v: the checked address must be dialled, not the name", *dialled)
	}
	for _, host := range []string{"public.ex", "loop.lan", "127.0.0.1", "169.254.169.254"} {
		if _, err := c.Get("http://" + host + ":" + port(srv) + "/"); !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v, want refused", host, err)
		}
	}
	// A name with a refused and an allowed address dials the allowed one.
	if _, err := c.Get("http://mixed.lan:" + port(srv) + "/"); err != nil {
		t.Fatal(err)
	}
	if last := (*dialled)[len(*dialled)-1]; last != "198.51.100.30:"+port(srv) {
		t.Fatalf("dialled %s", last)
	}
}

func TestDNSRebindingRefused(t *testing.T) {
	srv, g, _ := guardedServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}),
		map[string][][]netip.Addr{"flip.lan": {addrs("198.51.100.5"), addrs("127.0.0.1")}}, "198.51.100.0/24")
	tr := HTTPClient(g.DialFunc(nil), TLSOptions{})
	tr.Transport.(capped).rt.(*http.Transport).DisableKeepAlives = true
	if _, err := tr.Get("http://flip.lan:" + port(srv) + "/"); err != nil {
		t.Fatalf("first answer: %v", err)
	}
	if _, err := tr.Get("http://flip.lan:" + port(srv) + "/"); !errors.Is(err, ErrRefused) {
		t.Fatalf("rebound to loopback: %v, want refused", err)
	}
}

func TestRealDialerControlHook(t *testing.T) {
	// Without a test dialer the real net.Dialer runs, and its Control hook
	// refuses loopback even when the check before it were skipped.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	g := &Guard{Allow: mustPrefixes(t, "10.0.0.0/8")}
	if _, err := g.DialFunc(nil)(context.Background(), "tcp", srv.Listener.Addr().String()); !errors.Is(err, ErrRefused) {
		t.Fatalf("loopback: %v", err)
	}
	conn, err := g.DialFunc(mustPrefixes(t, "127.0.0.0/8"))(context.Background(), "tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("listed loopback: %v", err)
	}
	conn.Close()
}

func TestRedirects(t *testing.T) {
	var srv *httptest.Server
	srv, g, _ := guardedServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/same":
			http.Redirect(w, r, "/ok", http.StatusFound)
		case "/other":
			http.Redirect(w, r, "http://other.lan:"+port(srv)+"/ok", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		default:
			io.WriteString(w, "ok")
		}
	}), map[string][][]netip.Addr{"ha.lan": {addrs("198.51.100.20")}, "other.lan": {addrs("198.51.100.21")}}, "198.51.100.0/24")
	c := HTTPClient(g.DialFunc(nil), TLSOptions{})
	base := "http://ha.lan:" + port(srv)
	resp, err := c.Get(base + "/same")
	if err != nil {
		t.Fatalf("same-host redirect: %v", err)
	}
	resp.Body.Close()
	if _, err := c.Get(base + "/other"); err == nil || !strings.Contains(err.Error(), "another host") {
		t.Fatalf("redirect to another host: %v", err)
	}
	if _, err := c.Get(base + "/loop"); err == nil || !strings.Contains(err.Error(), "redirects") {
		t.Fatalf("redirect loop: %v", err)
	}
}

func TestBodyCap(t *testing.T) {
	big := strings.Repeat("x", MaxBody+10)
	srv, g, _ := guardedServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/declared" {
			w.Header().Set("Content-Length", strconv.Itoa(len(big)))
			io.WriteString(w, big)
			return
		}
		w.(http.Flusher).Flush() // chunked: no length up front
		io.WriteString(w, big)
	}), map[string][][]netip.Addr{"ha.lan": {addrs("198.51.100.20")}}, "198.51.100.0/24")
	c := HTTPClient(g.DialFunc(nil), TLSOptions{})
	if _, err := c.Get("http://ha.lan:" + port(srv) + "/declared"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("declared length: %v", err)
	}
	resp, err := c.Get("http://ha.lan:" + port(srv) + "/chunked")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := io.ReadAll(resp.Body); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("chunked: %v", err)
	}
}

func TestNoProxyFromEnvironment(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://198.51.100.99:3128")
	c := HTTPClient((&Guard{}).DialFunc(nil), TLSOptions{})
	if c.Transport.(capped).rt.(*http.Transport).Proxy != nil {
		t.Fatal("a proxy would bypass the guard")
	}
}

func TestParseRoutes(t *testing.T) {
	in := "Iface\tDestination\tGateway \tFlags\nfoo\t00000000\t010011AC\t0003\nfoo\t000011AC\t00000000\t0001\n"
	got := parseRoutes(strings.NewReader(in))
	if len(got) != 1 || got[0] != netip.MustParseAddr("172.17.0.1") {
		t.Fatalf("got %v", got)
	}
}
