package nut

import (
	"context"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/nut/nutfake"
)

func TestSplitLine(t *testing.T) {
	cases := map[string][]string{
		`UPS ups "Rack UPS"`:                         {"UPS", "ups", "Rack UPS"},
		`VAR ups ups.status "OL CHRG"`:               {"VAR", "ups", "ups.status", "OL CHRG"},
		`VAR ups device.model "a \"quoted\" \\ one"`: {"VAR", "ups", "device.model", `a "quoted" \ one`},
		`VAR ups x ""`:                               {"VAR", "ups", "x", ""},
		`  UPS   a   "b"  `:                          {"UPS", "a", "b"},
	}
	for in, want := range cases {
		got, err := splitLine(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	if _, err := splitLine(`VAR ups x "open`); err == nil {
		t.Error("an unterminated quote must fail")
	}
}

func TestQuoteRoundTrip(t *testing.T) {
	for _, v := range []string{`plain`, `a "b" c`, `back\slash`, `"`, ``} {
		got, err := splitLine("X " + quote(v))
		if err != nil || len(got) != 2 || got[1] != v {
			t.Errorf("%q round trip: %q %v", v, got, err)
		}
	}
}

func TestHasToken(t *testing.T) {
	if !hasToken("OB DISCHRG LB", "OB") || !hasToken("OB DISCHRG LB", "LB") || hasToken("OL CHRG", "OB") || hasToken("OVERLOAD", "OVER") {
		t.Fatal("token match")
	}
}

func TestValuesMapping(t *testing.T) {
	now := time.Now()
	vals := valuesOf("e", map[string]string{"ups.status": "OB DISCHRG LB RB OVER", "battery.charge": "42", "ups.load": "abc",
		"device.mfr": "X"}, now)
	got := map[string]string{}
	for _, v := range vals {
		got[v.Key] = v.Raw
	}
	want := map[string]string{"status": "OB DISCHRG LB RB OVER", "on_battery": "true", "low_battery": "true", "replace_battery": "true",
		"overload": "true", "battery_charge": "42", "manufacturer": "X"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	vals = valuesOf("e", map[string]string{"ups.status": "OL"}, now)
	for _, v := range vals {
		if v.Kind == "bool" && v.Raw != "false" {
			t.Errorf("%s = %s", v.Key, v.Raw)
		}
	}
	if len(valuesOf("e", map[string]string{}, now)) != 0 {
		t.Error("missing variables must write nothing")
	}
}

func TestValidate(t *testing.T) {
	ty := nutType{}
	ok := integrations.Config{"host": "host1.example.net"}
	if err := ty.Validate(ok); err != nil {
		t.Fatal(err)
	}
	bad := []integrations.Config{
		{}, {"host": "http://host1"}, {"host": "a/b"}, {"host": "h", "port": 70000}, {"host": "h", "port": 0},
		{"host": "h", "timeout": "0s"}, {"host": "h", "timeout": "5m"}, {"host": "h", "ups": []any{"a b"}}, {"host": "h", "ups": []any{`a"`}},
	}
	for _, c := range bad {
		if err := ty.Validate(c); err == nil {
			t.Errorf("%v must not validate", c)
		}
	}
}

func envFor(secrets map[string]string) integrations.Env {
	d := &net.Dialer{Timeout: 2 * time.Second}
	return integrations.Env{ID: "ups", Secrets: secrets, Dial: d.DialContext, Clock: integrations.NewFakeClock(time.Now())}
}

func cfgFor(s *nutfake.Server, extra integrations.Config) integrations.Config {
	h, p, _ := net.SplitHostPort(s.Addr)
	port := 0
	for _, c := range p {
		port = port*10 + int(c-'0')
	}
	c := integrations.Config{"host": h, "port": port}
	for k, v := range extra {
		c[k] = v
	}
	return c
}

func TestTestReportsUPSAndStatus(t *testing.T) {
	s := nutfake.New()
	defer s.Close()
	s.SetUPS("ups", nutfake.Demo("Rack UPS"))
	s.SetUPS("ups2", nutfake.Demo("Desk UPS"))
	r := nutType{}.Test(context.Background(), cfgFor(s, nil), envFor(nil))
	if !r.OK || !strings.Contains(r.Summary, "2 UPS: ups, ups2") || !strings.Contains(r.Summary, "OL CHRG") || r.Counts["ups"] != 2 {
		t.Fatalf("%+v", r)
	}
	if got := s.Received(); got[len(got)-1] != "LOGOUT" {
		t.Errorf("no LOGOUT: %v", got)
	}
}

func TestAuthOnlyWhenSet(t *testing.T) {
	s := nutfake.New()
	defer s.Close()
	s.SetUPS("ups", nutfake.Demo("U"))
	nutType{}.Test(context.Background(), cfgFor(s, nil), envFor(nil))
	for _, l := range s.Received() {
		if strings.HasPrefix(l, "USERNAME") || strings.HasPrefix(l, "PASSWORD") {
			t.Fatalf("auth sent without config: %v", s.Received())
		}
	}
	s.Require("monuser", "s3cret-pw")
	r := nutType{}.Test(context.Background(), cfgFor(s, nil), envFor(nil))
	if r.OK || !strings.Contains(r.Summary, "ACCESS-DENIED") {
		t.Fatalf("%+v", r)
	}
	r = nutType{}.Test(context.Background(), cfgFor(s, integrations.Config{"username": "monuser"}), envFor(map[string]string{"password": "s3cret-pw"}))
	if !r.OK {
		t.Fatalf("%+v", r)
	}
	r = nutType{}.Test(context.Background(), cfgFor(s, integrations.Config{"username": "monuser"}), envFor(map[string]string{"password": "wrong-pw-value"}))
	if r.OK || strings.Contains(r.Summary, "wrong-pw-value") || strings.Contains(r.Summary, "s3cret-pw") {
		t.Fatalf("%+v", r)
	}
}

func TestTestErrors(t *testing.T) {
	s := nutfake.New()
	s.SetUPS("ups", nutfake.Demo("U"))
	// unknown configured UPS
	r := nutType{}.Test(context.Background(), cfgFor(s, integrations.Config{"ups": []any{"nope"}}), envFor(nil))
	if r.OK || !strings.Contains(r.Summary, "UNKNOWN-UPS") || !strings.Contains(r.Summary, "nope") {
		t.Fatalf("%+v", r)
	}
	// stale driver still counts as reachable
	s.SetUPS("ups", nutfake.UPS{Desc: "U", Err: "DATA-STALE"})
	r = nutType{}.Test(context.Background(), cfgFor(s, nil), envFor(nil))
	if !r.OK || !strings.Contains(r.Summary, "DATA-STALE") {
		t.Fatalf("%+v", r)
	}
	// no UPS at all
	s.RemoveUPS("ups")
	r = nutType{}.Test(context.Background(), cfgFor(s, nil), envFor(nil))
	if r.OK || !strings.Contains(r.Summary, "no UPS") {
		t.Fatalf("%+v", r)
	}
	// denied
	s.DenyAll()
	r = nutType{}.Test(context.Background(), cfgFor(s, nil), envFor(nil))
	if r.OK || !strings.Contains(r.Summary, "ACCESS-DENIED") {
		t.Fatalf("%+v", r)
	}
	// refused connection
	cfg := cfgFor(s, nil)
	s.Close()
	r = nutType{}.Test(context.Background(), cfg, envFor(nil))
	if r.OK || !strings.Contains(r.Summary, "refused") {
		t.Fatalf("%+v", r)
	}
}

func TestDescribeNetworkRefusal(t *testing.T) {
	err := integrations.ErrRefused
	got := Describe("host1:3493", err)
	if !strings.Contains(got, "network.allow") {
		t.Fatal(got)
	}
}

func TestCollectOne(t *testing.T) {
	s := nutfake.New()
	defer s.Close()
	s.SetUPS("ups", nutfake.Demo("Rack UPS"))
	s.SetUPS("stale", nutfake.UPS{Desc: "Unavailable", Err: "DATA-STALE"})
	ty := nutType{}
	inst, err := ty.New(cfgFor(s, integrations.Config{"host_node": "host1"}), envFor(nil))
	if err != nil {
		t.Fatal(err)
	}
	p, err := inst.(*instance).collect(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(p.nodes) != 2 || p.nodes[0].Name != "Rack UPS" && p.nodes[1].Name != "Rack UPS" || len(p.links) != 2 || p.links[0].ToNode != "host1" {
		t.Fatalf("%+v", p)
	}
	if !p.up[p.nodes[0].Ext] && !p.up[p.nodes[1].Ext] || len(p.issues) != 1 {
		t.Fatalf("%+v", p)
	}
	for _, n := range p.nodes {
		if n.Name == "Unavailable" {
			t.Error("the placeholder description must not be the name")
		}
	}
}

func TestTestVersionIsTheServerNotTheUPSFirmware(t *testing.T) {
	s := nutfake.New()
	defer s.Close()
	s.SetUPS("ups", nutfake.Demo("Rack UPS")) // ups.firmware is "878.L4 .I"
	r := nutType{}.Test(context.Background(), cfgFor(s, nil), envFor(nil))
	if !r.OK || r.Version != "2.8.1" {
		t.Fatalf("version %q: %+v", r.Version, r)
	}
	// A server that does not answer VER gives no version, never the firmware.
	s.SetVersion("")
	r = nutType{}.Test(context.Background(), cfgFor(s, nil), envFor(nil))
	if !r.OK || r.Version != "" {
		t.Fatalf("no VER: version %q: %+v", r.Version, r)
	}
}

func TestParseVER(t *testing.T) {
	for in, want := range map[string]string{
		"Network UPS Tools upsd 2.8.1 - https://www.networkupstools.org/":  "2.8.1",
		"Network UPS Tools upsd 2.7.4-2 - http://www.networkupstools.org/": "2.7.4-2",
		"something else": "",
		"":               "",
	} {
		if got := parseVER(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
