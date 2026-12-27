package config

import (
	"strings"
	"testing"
	"time"
)

func testDefaults() ProbeDefaults {
	return ProbeDefaults{
		Interval: Duration{Duration: time.Minute}, Timeout: Duration{Duration: 5 * time.Second},
		DownAfter: 2, BackAfter: 3,
	}
}

func TestValidateProbeCheckMatchesValidate(t *testing.T) {
	for name, c := range map[string]ProbeCheck{
		"bad type":     {ID: "a", Node: "host1", Type: "icmp", Target: "x"},
		"no id":        {Node: "host1", Type: "tcp", Target: "h:1"},
		"http no url":  {ID: "a", Node: "host1", Type: "http", Target: "host"},
		"short":        {ID: "a", Node: "host1", Type: "tcp", Target: "h:1", Interval: Duration{Duration: time.Second}},
		"bad timeout":  {ID: "a", Node: "host1", Type: "tcp", Target: "h:1", Timeout: Duration{Duration: -time.Second}},
		"empty target": {ID: "a", Node: "host1", Type: "tcp"},
		"tls scheme":   {ID: "a", Node: "host1", Type: "tls", Target: "http://example.org"},
		"bad status":   {ID: "a", Node: "host1", Type: "http", Target: "http://example.org", ExpectStatus: 99},
		"tls bad port": {ID: "a", Node: "host1", Type: "tls", Target: "example.org:99999"},
	} {
		p := Probes{Defaults: testDefaults(), Checks: []ProbeCheck{c}}
		p.applyDefaults()
		full := p.validate()
		one := ValidateProbeCheck(&c, testDefaults())
		if full == nil || one == nil {
			t.Errorf("%s: validate = %v, ValidateProbeCheck = %v", name, full, one)
			continue
		}
		want, ok := strings.CutPrefix(full.Error(), "probes.checks[0]")
		got, ok2 := strings.CutPrefix(one.Error(), "check")
		if !ok || !ok2 || got != want {
			t.Errorf("%s: validate %q, ValidateProbeCheck %q", name, full, one)
		}
	}
}

func TestValidateProbeCheckAppliesDefaults(t *testing.T) {
	tcp := ProbeCheck{ID: "ssh", Node: "host1", Type: "tcp", Target: "example.org"}
	if err := ValidateProbeCheck(&tcp, testDefaults()); err != nil {
		t.Fatal(err)
	}
	d := testDefaults()
	if tcp.Interval != d.Interval || tcp.Timeout != d.Timeout || tcp.DownAfter != 2 || tcp.BackAfter != 3 {
		t.Errorf("defaults not applied: %+v", tcp)
	}
	if tcp.Target != "example.org:22" {
		t.Errorf("target %q", tcp.Target)
	}
	web := ProbeCheck{ID: "web", Node: "host1", Type: "http", Target: "https://files.example.org/"}
	if err := ValidateProbeCheck(&web, testDefaults()); err != nil {
		t.Fatal(err)
	}
	if web.ExpectStatus != 200 {
		t.Errorf("expect_status %d", web.ExpectStatus)
	}
}

func dnsCheck(mod func(*ProbeCheck)) ProbeCheck {
	c := ProbeCheck{ID: "name", Node: "host1", Type: "dns", Target: "files.example.org"}
	mod(&c)
	return c
}

// wantCheckError fails unless c is refused with an error that holds want.
func wantCheckError(t *testing.T, name string, c ProbeCheck, want string) {
	t.Helper()
	err := ValidateProbeCheck(&c, testDefaults())
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%s: err = %v, want it to hold %q", name, err, want)
	}
}

func TestProbeCheckDNSValidation(t *testing.T) {
	for name, tc := range map[string]struct {
		mod  func(*ProbeCheck)
		want string
	}{
		"no target":        {func(c *ProbeCheck) { c.Target = " " }, "target"},
		"record":           {func(c *ProbeCheck) { c.Record = "AXFR" }, "record"},
		"ptr name":         {func(c *ProbeCheck) { c.Record = "PTR" }, "target"},
		"resolver port":    {func(c *ProbeCheck) { c.Resolver = "dns.example.org:99999" }, "resolver"},
		"a not an ip":      {func(c *ProbeCheck) { c.Expect = []string{"not-an-ip"} }, "expect"},
		"a ipv6":           {func(c *ProbeCheck) { c.Expect = []string{"2001:db8::1"} }, "expect"},
		"aaaa ipv4":        {func(c *ProbeCheck) { c.Record, c.Expect = "AAAA", []string{"192.0.2.1"} }, "expect"},
		"srv no port":      {func(c *ProbeCheck) { c.Record, c.Expect = "SRV", []string{"host1.example.org"} }, "expect"},
		"srv bad port":     {func(c *ProbeCheck) { c.Record, c.Expect = "SRV", []string{"host1.example.org:0"} }, "expect"},
		"srv no host":      {func(c *ProbeCheck) { c.Record, c.Expect = "SRV", []string{":389"} }, "expect"},
		"empty txt":        {func(c *ProbeCheck) { c.Record, c.Expect = "TXT", []string{"a", " "} }, "expect"},
		"second not an ip": {func(c *ProbeCheck) { c.Expect = []string{"192.0.2.1", "x"} }, "expect"},
	} {
		wantCheckError(t, name, dnsCheck(tc.mod), tc.want)
	}

	for _, target := range []string{
		"files.example.org:53", "http://files.example.org", "files example.org", "files.example.org/x",
		"files..example.org", ".files.example.org", "files.example.org..", ".",
		"-files.example.org", "files-.example.org", "192.0.2.1", "2001:db8::1",
		strings.Repeat("a", 64) + ".example.org",
		strings.Repeat("a.", 126) + "aa",
	} {
		wantCheckError(t, target, dnsCheck(func(c *ProbeCheck) { c.Target = target }), "is not a DNS name")
	}

	c := dnsCheck(func(c *ProbeCheck) {
		c.Record, c.Resolver, c.Expect = "aaaa", "192.0.2.53", []string{"2001:db8::1"}
	})
	if err := ValidateProbeCheck(&c, testDefaults()); err != nil {
		t.Fatal(err)
	}
	if c.Record != "AAAA" || c.Resolver != "192.0.2.53:53" || c.Target != "files.example.org" {
		t.Errorf("record %q resolver %q target %q", c.Record, c.Resolver, c.Target)
	}

	for name, mod := range map[string]func(*ProbeCheck){
		"default": func(*ProbeCheck) {},
		"ptr":     func(c *ProbeCheck) { c.Record, c.Target = "ptr", "2001:db8::1" },
		"srv": func(c *ProbeCheck) {
			c.Record, c.Target, c.Expect = "SRV", "_ldap._tcp.example.org", []string{"host1.example.org:389"}
		},
		"mx":           func(c *ProbeCheck) { c.Record, c.Expect = "MX", []string{"host1.example.org"} },
		"trailing dot": func(c *ProbeCheck) { c.Target = "files.example.org." },
		"one label":    func(c *ProbeCheck) { c.Target = "host1" },
		"longest": func(c *ProbeCheck) {
			c.Target = strings.Repeat("a", 63) + "." + strings.Repeat("a.", 94) + "a."
		},
		"253 bytes": func(c *ProbeCheck) { c.Target = strings.Repeat("a.", 126) + "a." },
	} {
		c := dnsCheck(mod)
		if err := ValidateProbeCheck(&c, testDefaults()); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if name == "default" && (c.Record != "A" || c.Resolver != "") {
			t.Errorf("default: record %q resolver %q", c.Record, c.Resolver)
		}
	}
}

func TestProbeCheckFieldsOnWrongType(t *testing.T) {
	tcp := func(mod func(*ProbeCheck)) ProbeCheck {
		c := ProbeCheck{ID: "a", Node: "host1", Type: "tcp", Target: "example.org"}
		mod(&c)
		return c
	}
	for want, mod := range map[string]func(*ProbeCheck){
		"record applies to dns checks only":       func(c *ProbeCheck) { c.Record = "A" },
		"resolver applies to dns checks only":     func(c *ProbeCheck) { c.Resolver = "192.0.2.53" },
		"expect applies to dns checks only":       func(c *ProbeCheck) { c.Expect = []string{"192.0.2.1"} },
		"json_path applies to http checks only":   func(c *ProbeCheck) { c.JSONPath = "ok" },
		"json_expect applies to http checks only": func(c *ProbeCheck) { c.JSONExpect = "true" },
	} {
		wantCheckError(t, want, tcp(mod), want)
	}
}

func TestProbeCheckJSONPathValidation(t *testing.T) {
	web := func(path, expect string) ProbeCheck {
		return ProbeCheck{ID: "web", Node: "host1", Type: "http", Target: "https://files.example.org/",
			JSONPath: path, JSONExpect: expect}
	}
	wantCheckError(t, "bad path", web("a..b", ""), "json_path")
	wantCheckError(t, "expect alone", web("", "true"), "json_expect")
	for _, c := range []ProbeCheck{web("checks.db.ok", "true"), web("items[0].state", "")} {
		if err := ValidateProbeCheck(&c, testDefaults()); err != nil {
			t.Errorf("%s: %v", c.JSONPath, err)
		}
	}
}

func TestExpectFailureRefusesAffectsTrue(t *testing.T) {
	yes, no := true, false
	c := ProbeCheck{ID: "a", Node: "host1", Type: "tcp", Target: "example.org", ExpectFailure: true, AffectsNode: &yes}
	wantCheckError(t, "affects true", c, "expect_failure cannot be combined with affects_node: true")
	for _, affects := range []*bool{nil, &no} {
		c.AffectsNode = affects
		one := c
		if err := ValidateProbeCheck(&one, testDefaults()); err != nil {
			t.Errorf("affects %v: %v", affects, err)
		}
	}
}

func TestTypeListMessage(t *testing.T) {
	c := ProbeCheck{ID: "a", Node: "host1", Type: "icmp", Target: "example.org"}
	wantCheckError(t, "icmp", c, `type "icmp" is not valid; use tcp, http, tls or dns`)
}
