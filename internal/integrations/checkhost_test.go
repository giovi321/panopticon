package integrations

import (
	"context"
	"errors"
	"net/netip"
	"testing"
)

type oneAddr struct{ a netip.Addr }

func (r oneAddr) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{r.a}, nil
}

func TestCheckHost(t *testing.T) {
	g := &Guard{Resolver: oneAddr{netip.MustParseAddr("203.0.113.10")}}
	g.SetAllowList(mustPrefixes(t, "10.0.0.0/8"), nil)
	if err := g.CheckHost(context.Background(), "api.example.net"); !errors.Is(err, ErrRefused) {
		t.Errorf("public host outside the list: %v", err)
	}
	g.SetAllowList(mustPrefixes(t, "10.0.0.0/8"), []string{"api.example.net"})
	if err := g.CheckHost(context.Background(), "api.example.net"); err != nil {
		t.Errorf("listed host: %v", err)
	}
	if err := g.CheckHost(context.Background(), "192.0.2.7"); !errors.Is(err, ErrRefused) {
		t.Errorf("address outside the list: %v", err)
	}
}
