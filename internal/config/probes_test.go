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
