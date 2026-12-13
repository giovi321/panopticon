package integrations

import (
	"context"
	"net"
	"net/netip"
)

// CheckHost reports whether a connection of an AI target to host (a name or
// an address) would pass the guard: nil when it would, an error wrapping
// ErrRefused when every address it resolves to is outside network.allow. A
// name that does not resolve is not a refusal. It is for a warning at start;
// the dial itself checks again.
func (g *Guard) CheckHost(ctx context.Context, host string) error {
	if a, err := netip.ParseAddr(host); err == nil {
		return g.check("", a, nil, true)
	}
	r := g.Resolver
	if r == nil {
		r = net.DefaultResolver
	}
	lctx, cancel := context.WithTimeout(ctx, DialTimeout)
	defer cancel()
	addrs, err := r.LookupNetIP(lctx, "ip", host)
	if err != nil {
		return nil
	}
	var refused error
	for _, a := range addrs {
		err := g.check(host, a, nil, true)
		if err == nil {
			return nil
		}
		refused = err
	}
	return refused
}
