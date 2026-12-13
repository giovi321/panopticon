package auth

import (
	"net/http/httptest"
	"net/netip"
	"testing"
)

func prefixes(t *testing.T, s ...string) []netip.Prefix {
	t.Helper()
	var out []netip.Prefix
	for _, x := range s {
		out = append(out, netip.MustParsePrefix(x))
	}
	return out
}

func TestForwardedOnlyFromTrusted(t *testing.T) {
	trusted := prefixes(t, "192.0.2.0/24", "2001:db8::/32")
	cases := []struct {
		name, remote, xff, want string
	}{
		{"no proxies, header ignored", "198.51.100.7:4000", "203.0.113.9", "198.51.100.7"},
		{"untrusted peer cannot spoof", "198.51.100.7:4000", "192.0.2.1", "198.51.100.7"},
		{"trusted peer, one hop", "192.0.2.10:4000", "203.0.113.9", "203.0.113.9"},
		{"trusted peer, client forged a first entry", "192.0.2.10:4000", "203.0.113.50, 203.0.113.9", "203.0.113.9"},
		{"trusted hops skipped", "192.0.2.10:4000", "203.0.113.9, 192.0.2.77", "203.0.113.9"},
		{"all hops trusted", "192.0.2.10:4000", "192.0.2.5, 192.0.2.6", "192.0.2.5"},
		{"no header", "192.0.2.10:4000", "", "192.0.2.10"},
		{"garbage header", "192.0.2.10:4000", "not-an-address", "192.0.2.10"},
		{"ipv6 trusted", "[2001:db8::1]:4000", "203.0.113.9", "203.0.113.9"},
		{"mapped ipv4 peer", "[::ffff:192.0.2.10]:4000", "203.0.113.9", "203.0.113.9"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		list := trusted
		if c.name == "no proxies, header ignored" {
			list = nil
		}
		if got := ClientAddr(r, list).String(); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestForwardedProtoOnlyFromTrusted(t *testing.T) {
	trusted := prefixes(t, "192.0.2.0/24")
	for remote, want := range map[string]bool{"192.0.2.10:1": true, "198.51.100.7:1": false} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		r.Header.Set("X-Forwarded-Proto", "https")
		if got := isHTTPS(r, trusted); got != want {
			t.Errorf("%s: %v, want %v", remote, got, want)
		}
	}
}
