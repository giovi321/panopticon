package probe

import (
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

// truncatedName is answered over UDP with the truncation flag and no records.
const truncatedName = "big.example.org."

// failingName is answered with SERVFAIL.
const failingName = "fail.example.org."

// startDNS serves zone on 127.0.0.1 over UDP and TCP on one port. Keys are
// fully qualified lower case names; other names get NXDOMAIN.
// Each seen function gets the name of every question.
func startDNS(t *testing.T, zone map[string][]dnsmessage.Resource, seen ...func(string)) string {
	t.Helper()
	var ln net.Listener
	var pc net.PacketConn
	for i := 0; pc == nil; i++ {
		var err error
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		if pc, err = net.ListenPacket("udp", ln.Addr().String()); err != nil {
			ln.Close()
			if i == 20 {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(func() { ln.Close(); pc.Close() })
	go func() {
		buf := make([]byte, 512)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			var in dnsmessage.Message
			if in.Unpack(buf[:n]) == nil && len(in.Questions) == 1 {
				for _, f := range seen {
					f(in.Questions[0].Name.String())
				}
			}
			if res := dnsReply(zone, buf[:n], true); res != nil {
				pc.WriteTo(res, from)
			}
		}
	}()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveDNSStream(c, zone)
		}
	}()
	return ln.Addr().String()
}

func serveDNSStream(c net.Conn, zone map[string][]dnsmessage.Resource) {
	defer c.Close()
	for {
		var size uint16
		if binary.Read(c, binary.BigEndian, &size) != nil {
			return
		}
		req := make([]byte, size)
		if _, err := io.ReadFull(c, req); err != nil {
			return
		}
		res := dnsReply(zone, req, false)
		if res == nil {
			return
		}
		c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(res))), res...))
	}
}

func dnsReply(zone map[string][]dnsmessage.Resource, req []byte, udp bool) []byte {
	var in dnsmessage.Message
	if in.Unpack(req) != nil || len(in.Questions) != 1 {
		return nil
	}
	q := in.Questions[0]
	name := strings.ToLower(q.Name.String())
	out := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: in.ID, Response: true, Authoritative: true, RecursionAvailable: true},
		Questions: in.Questions,
	}
	records, known := zone[name]
	switch {
	case name == failingName:
		out.RCode = dnsmessage.RCodeServerFailure
	case !known:
		out.RCode = dnsmessage.RCodeNameError
	case udp && name == truncatedName:
		out.Truncated = true
	default:
		out.Answers = dnsAnswers(zone, records, q.Type)
	}
	res, err := out.Pack()
	if err != nil {
		return nil
	}
	return res
}

// dnsAnswers picks the records of one type, following an alias.
func dnsAnswers(zone map[string][]dnsmessage.Resource, records []dnsmessage.Resource, t dnsmessage.Type) []dnsmessage.Resource {
	var out []dnsmessage.Resource
	for _, r := range records {
		switch {
		case r.Header.Type == t:
			out = append(out, r)
		case r.Header.Type == dnsmessage.TypeCNAME:
			target := r.Body.(*dnsmessage.CNAMEResource).CNAME.String()
			out = append(out, r)
			out = append(out, dnsAnswers(zone, zone[target], t)...)
		}
	}
	return out
}

func rr(name string, body dnsmessage.ResourceBody) dnsmessage.Resource {
	var t dnsmessage.Type
	switch body.(type) {
	case *dnsmessage.AResource:
		t = dnsmessage.TypeA
	case *dnsmessage.AAAAResource:
		t = dnsmessage.TypeAAAA
	case *dnsmessage.CNAMEResource:
		t = dnsmessage.TypeCNAME
	case *dnsmessage.MXResource:
		t = dnsmessage.TypeMX
	case *dnsmessage.TXTResource:
		t = dnsmessage.TypeTXT
	case *dnsmessage.NSResource:
		t = dnsmessage.TypeNS
	case *dnsmessage.UnknownResource:
		t = body.(*dnsmessage.UnknownResource).Type
	case *dnsmessage.PTRResource:
		t = dnsmessage.TypePTR
	}
	return dnsmessage.Resource{
		Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName(name), Type: t, Class: dnsmessage.ClassINET, TTL: 60},
		Body:   body,
	}
}

// srvBody is SRV RDATA encoded by hand: priority, weight, port, then the
// fully qualified target as an uncompressed wire format name.
func srvBody(priority, weight, port uint16, target string) *dnsmessage.UnknownResource {
	var data []byte
	for _, v := range []uint16{priority, weight, port} {
		data = binary.BigEndian.AppendUint16(data, v)
	}
	for _, label := range strings.Split(strings.TrimSuffix(target, "."), ".") {
		data = append(append(data, byte(len(label))), label...)
	}
	return &dnsmessage.UnknownResource{Type: dnsmessage.TypeSRV, Data: append(data, 0)}
}
