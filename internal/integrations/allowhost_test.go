package integrations

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"reflect"
	"testing"
)

func TestParseAllow(t *testing.T) {
	p, h, err := ParseAllow([]string{"10.0.0.0/8", "127.0.0.1", "API.Example.net.", "::1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(p) != 3 || p[1] != netip.MustParsePrefix("127.0.0.1/32") || p[2] != netip.MustParsePrefix("::1/128") {
		t.Errorf("prefixes %v", p)
	}
	if !reflect.DeepEqual(h, []string{"api.example.net"}) {
		t.Errorf("hosts %v", h)
	}
	for _, bad := range []string{"https://api.example.net", "a b", "exa_mple.net", "host:443", ""} {
		if _, _, err := ParseAllow([]string{bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func dial(t *testing.T, g *Guard, explicit bool, host string) error {
	t.Helper()
	g.Dialer = func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("reached") }
	f := g.DialFunc(nil)
	if explicit {
		f = g.DialFuncExplicit()
	}
	_, err := f(context.Background(), "tcp", host+":443")
	return err
}

func TestHostNameEntry(t *testing.T) {
	res := &stubResolver{answers: map[string][][]netip.Addr{
		"api.example.net":   {{netip.MustParseAddr("203.0.113.10")}, {netip.MustParseAddr("203.0.113.10")}},
		"other.example.net": {{netip.MustParseAddr("203.0.113.11")}},
		"local.example.net": {{netip.MustParseAddr("127.0.0.1")}, {netip.MustParseAddr("127.0.0.1")}},
	}}
	g := &Guard{Allow: mustPrefixes(t, "10.0.0.0/8"), AllowHosts: []string{"api.example.net"}, Resolver: res}
	if err := dial(t, g, false, "api.example.net"); err == nil || errors.Is(err, ErrRefused) {
		t.Errorf("listed host: %v", err)
	}
	if err := dial(t, g, false, "other.example.net"); !errors.Is(err, ErrRefused) {
		t.Errorf("unlisted host: %v", err)
	}
	// An address behind a listed name is not allowed for that reason alone
	// when it is loopback.
	g.AllowHosts = []string{"local.example.net"}
	if err := dial(t, g, false, "local.example.net"); !errors.Is(err, ErrRefused) {
		t.Errorf("loopback behind a host name, not explicit: %v", err)
	}
	if err := dial(t, g, true, "local.example.net"); !errors.Is(err, ErrRefused) {
		t.Errorf("a host entry must not reach loopback in explicit mode either: %v", err)
	}
}

// A listed host that resolves (or is rebound) to an address a host name never
// opens is refused in both modes, even when the address itself is listed for
// unspecified and multicast.
func TestHostNameNeverOpensSpecialAddresses(t *testing.T) {
	for _, ip := range []string{"169.254.169.254", "127.0.0.1", "0.0.0.0", "224.0.0.1", "::1", "fe80::1"} {
		res := &stubResolver{answers: map[string][][]netip.Addr{"api.example.net": {{netip.MustParseAddr(ip)}, {netip.MustParseAddr(ip)}}}}
		g := &Guard{AllowHosts: []string{"api.example.net"}, Resolver: res}
		for _, explicit := range []bool{false, true} {
			if err := dial(t, g, explicit, "api.example.net"); !errors.Is(err, ErrRefused) {
				t.Errorf("%s explicit=%v: %v", ip, explicit, err)
			}
		}
	}
	for _, ip := range []string{"0.0.0.0", "224.0.0.1"} {
		g := &Guard{Allow: mustPrefixes(t, ip+"/32")}
		if err := dial(t, g, true, ip); !errors.Is(err, ErrRefused) {
			t.Errorf("%s listed on its own: %v", ip, err)
		}
	}
	g := &Guard{Allow: mustPrefixes(t, "169.254.169.254/32")}
	if err := dial(t, g, true, "169.254.169.254"); errors.Is(err, ErrRefused) {
		t.Errorf("a single-address entry: %v", err)
	}
}

func TestExplicitSingleAddressOnly(t *testing.T) {
	g := &Guard{Allow: mustPrefixes(t, "127.0.0.0/8")}
	if err := dial(t, g, true, "127.0.0.1"); !errors.Is(err, ErrRefused) {
		t.Errorf("a range must not reach loopback: %v", err)
	}
	g = &Guard{Allow: mustPrefixes(t, "127.0.0.1/32")}
	if err := dial(t, g, true, "127.0.0.1"); errors.Is(err, ErrRefused) {
		t.Errorf("a single-address entry: %v", err)
	}
	if err := dial(t, g, false, "127.0.0.1"); !errors.Is(err, ErrRefused) {
		t.Errorf("integrations keep their own rule: %v", err)
	}
}

func TestSetAllowListReplacesBoth(t *testing.T) {
	g := &Guard{Allow: mustPrefixes(t, "10.0.0.0/8"), AllowHosts: []string{"a.example.net"}}
	g.SetAllowList(mustPrefixes(t, "192.0.2.0/24"), []string{"b.example.net"})
	_, hosts := g.allowList()
	if !reflect.DeepEqual(hosts, []string{"b.example.net"}) {
		t.Errorf("hosts %v", hosts)
	}
	g.SetAllow(mustPrefixes(t, "10.0.0.0/8"))
	if _, hosts = g.allowList(); !reflect.DeepEqual(hosts, []string{"b.example.net"}) {
		t.Errorf("SetAllow dropped the hosts: %v", hosts)
	}
}

func TestSetAllowNormalisesHosts(t *testing.T) {
	g := &Guard{AllowHosts: []string{"API.Example.net."}}
	g.SetAllow(mustPrefixes(t, "10.0.0.0/8"))
	if _, hosts := g.allowList(); !reflect.DeepEqual(hosts, []string{"api.example.net"}) {
		t.Errorf("hosts %v", hosts)
	}
}
