package auth

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

func inPrefixes(a netip.Addr, list []netip.Prefix) bool {
	for _, p := range list {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func peerAddr(r *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return a.Unmap().WithZone("")
}

// ClientAddr is the address of the client. X-Forwarded-For is believed only
// when the connection comes from a trusted proxy; the list is then read from
// the right, skipping trusted hops, and the first other address is the
// client. Without a trusted peer, or with a header that does not parse, the
// peer address is the answer.
func ClientAddr(r *http.Request, trusted []netip.Prefix) netip.Addr {
	peer := peerAddr(r)
	if !peer.IsValid() || !inPrefixes(peer, trusted) {
		return peer
	}
	var hops []string
	for _, h := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(h, ",")...)
	}
	last := peer
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return peer
		}
		a = a.Unmap().WithZone("")
		if !inPrefixes(a, trusted) {
			return a
		}
		last = a
	}
	return last
}

// viaTrustedProxy reports whether the connection comes from a trusted proxy.
func viaTrustedProxy(r *http.Request, trusted []netip.Prefix) bool {
	p := peerAddr(r)
	return p.IsValid() && inPrefixes(p, trusted)
}

// isHTTPS reports whether the client used TLS: here, or at a trusted proxy.
func isHTTPS(r *http.Request, trusted []netip.Prefix) bool {
	if r.TLS != nil {
		return true
	}
	if !viaTrustedProxy(r, trusted) {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]), "https")
}
