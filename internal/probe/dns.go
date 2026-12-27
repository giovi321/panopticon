package probe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
)

// The two ways a resolver says it has nothing to answer with. Any other cause
// of a failed lookup says nothing about the record.
var (
	errNoSuchName  = errors.New("no such name")
	errEmptyAnswer = errors.New("empty answer")
)

func (r *runner) dns(ctx context.Context, s Spec) Result {
	res := net.DefaultResolver
	// The Go resolver reports a missing name and a name without the record
	// alike, so the replies of a set resolver are watched: one without an
	// error code means the name is there.
	var named atomic.Bool
	if s.Resolver != "" {
		res = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			c, err := r.dialer.DialContext(ctx, network, s.Resolver)
			if pc, ok := c.(net.PacketConn); err == nil && ok {
				return &replyConn{Conn: c, packet: pc, named: &named}, nil
			}
			return c, err
		}}
	}
	// The trailing dot keeps the system's search list and ndots out of the
	// lookup. An address, as a PTR target always is, stays as it is.
	target := s.Target
	if _, err := netip.ParseAddr(target); err != nil && !strings.HasSuffix(target, ".") {
		target += "."
	}
	answers, err := lookup(ctx, res, s.Record, target)
	var de *net.DNSError
	if errors.As(err, &de) {
		switch {
		case de.IsNotFound && named.Load():
			err = errEmptyAnswer
		case de.IsNotFound:
			err = errNoSuchName
		case s.Resolver != "":
			// The Go resolver names the system's server, not the one dialled.
			own := *de
			own.Server = s.Resolver
			err = &own
		}
	}
	if err == nil && len(answers) == 0 {
		err = errEmptyAnswer
	}
	for i := range answers {
		answers[i] = normDNS(s.Record, answers[i])
	}
	if err == nil {
		err = matchDNS(s.Record, answers, s.Expect)
	}
	out := Result{Class: classifyDNS(len(answers), err)}
	switch len(answers) {
	case 0:
	case 1:
		out.what = "1 record"
	default:
		out.what = fmt.Sprintf("%d records", len(answers))
	}
	if r.detail && len(answers) > 0 {
		out.Detail = &Detail{Answers: answers}
	}
	if err != nil {
		out.Err, out.cause = err.Error(), err
		return out
	}
	out.OK = true
	return out
}

// replyConn is a UDP connection to a resolver that notes a reply without an
// error code (QR bit set, RCODE 0).
type replyConn struct {
	net.Conn
	packet net.PacketConn // the same connection; the Go resolver looks for this
	named  *atomic.Bool
}

func (c *replyConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n >= 4 && b[2]&0x80 != 0 && b[3]&0x0f == 0 {
		c.named.Store(true)
	}
	return n, err
}

func (c *replyConn) ReadFrom(b []byte) (int, net.Addr, error)  { return c.packet.ReadFrom(b) }
func (c *replyConn) WriteTo(b []byte, a net.Addr) (int, error) { return c.packet.WriteTo(b, a) }

// lookup returns the values of the target's records of one type.
func lookup(ctx context.Context, r *net.Resolver, record, target string) ([]string, error) {
	var out []string
	switch record {
	case "A", "AAAA":
		network := "ip4"
		if record == "AAAA" {
			network = "ip6"
		}
		ips, err := r.LookupIP(ctx, network, target)
		for _, ip := range ips {
			out = append(out, ip.String())
		}
		return out, err
	case "CNAME":
		name, err := r.LookupCNAME(ctx, target)
		// A name with addresses and no alias comes back as itself.
		if err != nil || normDNS(record, name) == normDNS(record, target) {
			return nil, err
		}
		return []string{name}, nil
	case "MX":
		mx, err := r.LookupMX(ctx, target)
		for _, m := range mx {
			out = append(out, m.Host)
		}
		return out, err
	case "TXT":
		return r.LookupTXT(ctx, target)
	case "NS":
		ns, err := r.LookupNS(ctx, target)
		for _, n := range ns {
			out = append(out, n.Host)
		}
		return out, err
	case "SRV":
		_, srv, err := r.LookupSRV(ctx, "", "", target)
		for _, v := range srv {
			out = append(out, net.JoinHostPort(v.Target, strconv.Itoa(int(v.Port))))
		}
		return out, err
	case "PTR":
		return r.LookupAddr(ctx, target)
	}
	return nil, fmt.Errorf("unknown record type %s", record)
}

// matchDNS returns nil when every expected value is among the answers, which
// must be normalised already.
func matchDNS(record string, answers, expect []string) error {
	for _, want := range expect {
		if !slices.Contains(answers, normDNS(record, want)) {
			return fmt.Errorf("missing %s in the answer", want)
		}
	}
	return nil
}

// normDNS puts a value of a record into one spelling: addresses as netip
// prints them, names in lower case without the trailing dot, an SRV value as
// host:port. TXT values stay as they are.
func normDNS(record, v string) string {
	name := func(n string) string { return strings.ToLower(strings.TrimSuffix(n, ".")) }
	switch record {
	case "A", "AAAA":
		if a, err := netip.ParseAddr(v); err == nil {
			return a.String()
		}
	case "CNAME", "MX", "NS", "PTR":
		return name(v)
	case "SRV":
		if host, port, err := net.SplitHostPort(v); err == nil {
			return net.JoinHostPort(name(host), port)
		}
	}
	return v
}
