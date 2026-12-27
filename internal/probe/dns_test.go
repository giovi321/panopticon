package probe

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/giovi321/panopticon/internal/config"
)

func testZone() map[string][]dnsmessage.Resource {
	const host = "host1.example.org."
	name := dnsmessage.MustNewName
	a := func(owner, ip string) dnsmessage.Resource {
		return rr(owner, &dnsmessage.AResource{A: netip.MustParseAddr(ip).As4()})
	}
	return map[string][]dnsmessage.Resource{
		host: {
			a(host, "192.0.2.10"),
			a(host, "192.0.2.11"),
			rr(host, &dnsmessage.AAAAResource{AAAA: netip.MustParseAddr("2001:db8::10").As16()}),
			rr(host, &dnsmessage.MXResource{Pref: 10, MX: name("mail.example.org.")}),
			rr(host, &dnsmessage.NSResource{NS: name("ns1.example.org.")}),
		},
		"files.example.org.":       {rr("files.example.org.", &dnsmessage.TXTResource{TXT: []string{"v=spf1 -all"}})},
		"alias.example.org.":       {rr("alias.example.org.", &dnsmessage.CNAMEResource{CNAME: name(host)})},
		"_https._tcp.example.org.": {rr("_https._tcp.example.org.", srvBody(0, 0, 443, host))},
		"10.2.0.192.in-addr.arpa.": {rr("10.2.0.192.in-addr.arpa.", &dnsmessage.PTRResource{PTR: name(host)})},
		truncatedName:              {a(truncatedName, "192.0.2.20")},
	}
}

func dnsCheck(resolver, record, target string, expect ...string) Spec {
	return Spec{Type: typeDNS, Resolver: resolver, Record: record, Target: target, Expect: expect, Timeout: 2 * time.Second}
}

func runDNS(t *testing.T, s Spec) Result {
	t.Helper()
	return realRunner(time.Now(), nil).run(context.Background(), s)
}

func TestDNSEachRecordType(t *testing.T) {
	addr := startDNS(t, testZone())
	for _, c := range []struct{ record, target, expect string }{
		{"A", "host1.example.org", "192.0.2.10"},
		{"AAAA", "host1.example.org", "2001:db8::10"},
		{"CNAME", "alias.example.org", "host1.example.org."},
		{"MX", "host1.example.org", "mail.example.org"},
		{"TXT", "files.example.org", "v=spf1 -all"},
		{"NS", "host1.example.org", "ns1.example.org"},
		{"SRV", "_https._tcp.example.org", "host1.example.org:443"},
		{"PTR", "192.0.2.10", "host1.example.org"},
		// An address is its own answer.
		{"A", "192.0.2.1", "192.0.2.1"},
		{"AAAA", "2001:db8::1", "2001:db8::1"},
	} {
		if res := runDNS(t, dnsCheck(addr, c.record, c.target, c.expect)); !res.OK {
			t.Errorf("%s: %+v", c.record, res)
		}
	}
}

func TestDNSExpectSubset(t *testing.T) {
	addr := startDNS(t, testZone())
	if res := runDNS(t, dnsCheck(addr, "A", "host1.example.org", "192.0.2.11")); !res.OK {
		t.Errorf("subset: %+v", res)
	}
	res := runDNS(t, dnsCheck(addr, "A", "host1.example.org", "192.0.2.10", "192.0.2.99"))
	if res.OK || res.Err != "missing 192.0.2.99 in the answer" {
		t.Errorf("absent value: %+v", res)
	}
}

func TestDNSEmptyExpectNeedsOneRecord(t *testing.T) {
	addr := startDNS(t, testZone())
	if res := runDNS(t, dnsCheck(addr, "A", "host1.example.org")); !res.OK {
		t.Errorf("a record: %+v", res)
	}
	// A name with addresses and no alias has no CNAME record.
	if res := runDNS(t, dnsCheck(addr, "CNAME", "host1.example.org")); res.OK || res.Err != "empty answer" {
		t.Errorf("no alias: %+v", res)
	}
}

func TestDNSNXDOMAIN(t *testing.T) {
	addr := startDNS(t, testZone())
	for _, record := range []string{"A", "TXT", "CNAME"} {
		res := runDNS(t, dnsCheck(addr, record, "nothing.example.org"))
		if res.OK || res.Err != "no such name" || !errors.Is(res.cause, errNoSuchName) {
			t.Errorf("%s: %+v", record, res)
		}
	}
}

func TestDNSEmptyAnswer(t *testing.T) {
	addr := startDNS(t, testZone())
	for _, record := range []string{"TXT", "SRV"} {
		res := runDNS(t, dnsCheck(addr, record, "host1.example.org"))
		if res.OK || res.Err != "empty answer" || !errors.Is(res.cause, errEmptyAnswer) {
			t.Errorf("%s: %+v", record, res)
		}
	}
}

func TestDNSResolverUnreachable(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := pc.LocalAddr().String()
	pc.Close()
	s := dnsCheck(addr, "A", "host1.example.org")
	s.Timeout = time.Second
	start := time.Now()
	res := runDNS(t, s)
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Errorf("took %s", took)
	}
	if res.OK || res.Err == "" || errors.Is(res.cause, errNoSuchName) || errors.Is(res.cause, errEmptyAnswer) {
		t.Fatalf("result %+v", res)
	}
	var de *net.DNSError
	if !errors.As(res.cause, &de) || de.IsNotFound || de.Server != addr {
		t.Errorf("cause %#v, want a resolver failure naming %s", res.cause, addr)
	}
}

func TestDNSServerFailure(t *testing.T) {
	addr := startDNS(t, testZone())
	for _, record := range []string{"A", "TXT"} {
		res := runDNS(t, dnsCheck(addr, record, "fail.example.org"))
		var de *net.DNSError
		if res.OK || !errors.As(res.cause, &de) || de.IsNotFound || de.Server != addr {
			t.Errorf("%s: %+v", record, res)
		}
	}
}

// A name without the trailing dot would be subject to the system's search
// list, and could be answered by another name's records.
func TestDNSAsksTheAbsoluteName(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	addr := startDNS(t, testZone(), func(n string) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, n)
	})
	for _, c := range []struct{ record, target, want string }{
		{"A", "fail.example.org", "fail.example.org."},
		{"TXT", "fail.example.org.", "fail.example.org."},
	} {
		res := runDNS(t, dnsCheck(addr, c.record, c.target))
		var de *net.DNSError
		if !errors.As(res.cause, &de) || de.Name != c.want {
			t.Errorf("%s %s: looked up %+v, want the name %s", c.record, c.target, res.cause, c.want)
		}
	}
	for _, record := range []string{"A", "AAAA", "CNAME", "MX", "TXT", "NS", "SRV"} {
		runDNS(t, dnsCheck(addr, record, "host1"))
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(asked, "host1.") {
		t.Errorf("host1. was not asked for: %v", asked)
	}
	for _, n := range asked {
		if n != "host1." && n != "fail.example.org." {
			t.Errorf("asked for %s", n)
		}
	}
}

// Only a reply says that a name exists, not an echoed query.
func TestReplyConnNeedsAReply(t *testing.T) {
	for _, c := range []struct {
		flags []byte
		want  bool
	}{
		{[]byte{0, 1, 0x01, 0x00}, false}, // a query
		{[]byte{0, 1, 0x81, 0x83}, false}, // NXDOMAIN
		{[]byte{0, 1, 0x81, 0x80}, true},
	} {
		near, far := net.Pipe()
		go far.Write(c.flags)
		var named atomic.Bool
		conn := &replyConn{Conn: near, named: &named}
		if _, err := conn.Read(make([]byte, 16)); err != nil {
			t.Fatal(err)
		}
		near.Close()
		far.Close()
		if named.Load() != c.want {
			t.Errorf("flags %x: named %v", c.flags[2:], named.Load())
		}
	}
}

func TestDNSTCPFallback(t *testing.T) {
	addr := startDNS(t, testZone())
	if res := runDNS(t, dnsCheck(addr, "A", "big.example.org", "192.0.2.20")); !res.OK {
		t.Errorf("truncated answer: %+v", res)
	}
}

func TestMatchDNSNormalises(t *testing.T) {
	for _, c := range []struct{ record, answer, expect string }{
		{"CNAME", "HOST1.example.org.", "host1.example.org"},
		{"AAAA", "2001:db8::1", "2001:0db8:0:0:0:0:0:1"},
		{"SRV", "host1.example.org:443", "Host1.Example.org.:443"},
	} {
		if err := matchDNS(c.record, []string{normDNS(c.record, c.answer)}, []string{c.expect}); err != nil {
			t.Errorf("%s: %v", c.record, err)
		}
	}
	if err := matchDNS("TXT", []string{"Token"}, []string{"token"}); err == nil {
		t.Error("TXT values are case sensitive")
	}
}

func TestRunOnceDNSAnswers(t *testing.T) {
	addr := startDNS(t, testZone())
	res := RunOnce(context.Background(), config.ProbeCheck{
		ID: "dns", Node: "host1", Type: "dns", Target: "host1.example.org", Record: "A", Resolver: addr,
		Timeout: config.Duration{Duration: 2 * time.Second},
	}, Deps{})
	if !res.OK || res.Detail == nil {
		t.Fatalf("result %+v", res)
	}
	got := slices.Sorted(slices.Values(res.Detail.Answers))
	if !slices.Equal(got, []string{"192.0.2.10", "192.0.2.11"}) {
		t.Errorf("answers %v", got)
	}
	res = RunOnce(context.Background(), config.ProbeCheck{
		ID: "dns", Node: "host1", Type: "dns", Target: "host1.example.org", Record: "MX", Resolver: addr,
		Timeout: config.Duration{Duration: 2 * time.Second},
	}, Deps{})
	if res.Detail == nil || !slices.Equal(res.Detail.Answers, []string{"mail.example.org"}) {
		t.Errorf("result %+v detail %+v", res, res.Detail)
	}
}
