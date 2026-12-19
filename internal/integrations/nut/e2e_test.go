package nut_test

import (
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/inttest"
	"github.com/giovi321/panopticon/internal/integrations/nut"
	"github.com/giovi321/panopticon/internal/integrations/nut/nutfake"
	"github.com/giovi321/panopticon/internal/topo"
)

func TestInstanceMapsUPSAndFollowsPower(t *testing.T) {
	s := nutfake.New()
	defer s.Close()
	s.SetUPS("ups", nutfake.Demo("Rack UPS"))
	r := inttest.New(t, map[string]string{})
	if _, err := r.Map.CreateNode(topo.NodeInput{ID: "host1", Name: "host1", Kind: "host"}); err != nil {
		t.Fatal(err)
	}
	h, p := splitAddr(s.Addr)
	_, err := r.M.Create(integrations.Input{ID: "ups1", Type: nut.ID, Config: integrations.Config{
		"host": h, "port": p, "host_node": "host1", "allow_networks": []any{"127.0.0.1/32"}}}, "tester")
	if err != nil {
		t.Fatal(err)
	}
	item := func(k string) string { it, _ := r.Item("rack-ups", "nut/"+k); return it.Value }
	r.Eventually("the UPS items", func() bool {
		return item("status") == "OL CHRG" && item("battery_charge") == "100" && item("model") != ""
	})
	if item("on_battery") != "false" || item("ups_load") != "23" || item("input_voltage") != "230.4" || item("model") != "Smart-UPS 1500" {
		t.Fatalf("items: %q %q %q %q", item("on_battery"), item("ups_load"), item("input_voltage"), item("model"))
	}
	n, ok := r.State.Node("rack-ups")
	if !ok || n.Kind != "device" || n.Availability != "online" {
		t.Fatalf("%+v", n)
	}
	linked := false
	for _, l := range r.Map.Links() {
		if l.From == "rack-ups" && l.To == "host1" && l.Type == topo.RunsOn {
			linked = true
		}
	}
	if !linked {
		t.Fatal("no runs_on link to the host node")
	}

	// The power fails.
	u := nutfake.Demo("Rack UPS")
	u.Vars["ups.status"] = "OB DISCHRG"
	s.SetUPS("ups", u)
	r.Poll(30*time.Second, s.Conns)
	r.Eventually("on battery", func() bool { return item("on_battery") == "true" })

	// The driver loses the UPS: the node goes down.
	s.SetUPS("ups", nutfake.UPS{Desc: "Rack UPS", Err: "DATA-STALE"})
	r.Poll(30*time.Second, s.Conns)
	r.Eventually("offline", func() bool { n, _ := r.State.Node("rack-ups"); return n.Availability == "offline" })
}

func splitAddr(a string) (string, int) {
	i := len(a) - 1
	for a[i] != ':' {
		i--
	}
	port := 0
	for _, c := range a[i+1:] {
		port = port*10 + int(c-'0')
	}
	return a[:i], port
}
