package api_test

import (
	"encoding/json"
	"github.com/giovi321/panopticon/internal/brokerref"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/stacklight"
)

func withLight(t *testing.T) (*rig, *stacklight.Service) {
	r := newRig(t, nil)
	now := func() time.Time { return r.now }
	light := &stacklight.Service{Store: r.db, Issues: r.eng, Nodes: api.LiveNodes(r.st), Now: now}
	if err := light.Load(); err != nil {
		t.Fatal(err)
	}
	r.h = (&api.Server{State: r.st, Now: now, Engine: r.eng, DeleteNode: r.db.DeleteNode, Map: r.m, Light: light}).Handler()
	return r, light
}

type lightIssue struct {
	ID             int64            `json:"id"`
	AcknowledgedAt string           `json:"acknowledgedAt"`
	Light          stacklight.Tower `json:"light"`
}

func TestStackLightOnIssuesAndAck(t *testing.T) {
	r, _ := withLight(t)
	id := r.raise()

	ps := decode[[]lightIssue](t, r.do("GET", "/api/issues", ""))
	if len(ps) != 1 || ps[0].Light.State(stacklight.Yellow) != stacklight.Blink || ps[0].AcknowledgedAt != "" {
		t.Fatalf("a new warning blinks yellow: %+v", ps)
	}
	// Reading the issue does not acknowledge it.
	one := decode[lightIssue](t, r.do("GET", "/api/issues/L"+itoa(id), ""))
	if one.Light.State(stacklight.Yellow) != stacklight.Blink {
		t.Fatalf("GET must not acknowledge: %+v", one)
	}
	r.now = r.now.Add(time.Minute)
	w := r.do("POST", "/api/issues/L"+itoa(id)+"/ack", "")
	r.want(w, 200)
	acked := decode[lightIssue](t, w)
	if acked.Light.State(stacklight.Yellow) != stacklight.On || acked.AcknowledgedAt == "" {
		t.Fatalf("after ack: %+v", acked)
	}
	r.want(r.do("POST", "/api/issues/L999/ack", ""), 404)

	// The estate tower agrees.
	est := decode[struct {
		Estate stacklight.Tower            `json:"estate"`
		Nodes  map[string]stacklight.Tower `json:"nodes"`
	}](t, r.do("GET", "/api/stacklight", ""))
	if est.Estate.State(stacklight.Yellow) != stacklight.On || est.Estate.State(stacklight.Green) != stacklight.Off {
		t.Fatalf("estate: %+v", est.Estate)
	}
	// So does each host's own tower, for the dashboard card set to a node.
	if len(est.Nodes) != 1 {
		t.Fatalf("nodes: %+v", est.Nodes)
	}
	for _, tw := range est.Nodes {
		if tw.State(stacklight.Yellow) != stacklight.On {
			t.Fatalf("node tower: %+v", tw)
		}
	}

	// The host row carries the same light.
	hosts := decode[[]struct {
		ID    string            `json:"id"`
		Light *stacklight.Tower `json:"light"`
	}](t, r.do("GET", "/api/hosts", ""))
	if len(hosts) != 1 || hosts[0].Light == nil || hosts[0].Light.State(stacklight.Yellow) != stacklight.On {
		t.Fatalf("hosts: %+v", hosts)
	}
}

func TestDecisionAcknowledges(t *testing.T) {
	r, light := withLight(t)
	id := r.raise()
	r.now = r.now.Add(time.Minute)
	until := r.now.Add(time.Hour).Format(time.RFC3339)
	w := r.do("POST", "/api/issues/L"+itoa(id)+"/decisions", `{"kind":"snooze","until":"`+until+`"}`)
	r.want(w, 200)
	if p := decode[lightIssue](t, w); p.AcknowledgedAt == "" {
		t.Fatalf("a decision acknowledges: %+v", p)
	}

	// With ackOnDecision and ackOnOpen off, nothing acknowledges.
	r2, light2 := withLight(t)
	s := light2.Settings()
	s.AckOnDecision, s.AckOnOpen = false, false
	if _, err := light2.Put(s); err != nil {
		t.Fatal(err)
	}
	id2 := r2.raise()
	r2.want(r2.do("POST", "/api/issues/L"+itoa(id2)+"/decisions", `{"kind":"ignore"}`), 200)
	w = r2.do("POST", "/api/issues/L"+itoa(id2)+"/ack", "")
	r2.want(w, 200)
	if p := decode[lightIssue](t, w); p.AcknowledgedAt != "" {
		t.Fatalf("switched off, still acknowledged: %+v", p)
	}
	_ = light
}

func TestStackLightSettingsAPI(t *testing.T) {
	r, _ := withLight(t)
	got := decode[map[string]any](t, r.do("GET", "/api/settings/stacklight", ""))
	if got["lamps"] != float64(5) || got["blue"] != "decision_waiting" || got["greenOnHealthy"] != false {
		t.Fatalf("defaults: %v", got)
	}
	w := r.do("PUT", "/api/settings/stacklight", `{"lamps":4,"rateHz":2}`)
	r.want(w, 200)
	saved := decode[map[string]any](t, w)
	if saved["lamps"] != float64(4) || saved["rateHz"] != float64(2) || saved["white"] != "maintenance" {
		t.Fatalf("partial put: %v", saved)
	}
	if u := saved["unlit"].([]any); len(u) != 1 || u[0] != "maintenance" {
		t.Fatalf("unlit: %v", saved["unlit"])
	}
	for body, field := range map[string]string{
		`{"lamps":7}`:                  "lamps",
		`{"white":"decision_waiting"}`: "white",
		`{"colour":"red"}`:             "unknown field",
		`{"blink":{"red":"always"}}`:   "blink.red",
	} {
		w := r.do("PUT", "/api/settings/stacklight", body)
		if w.Code != 400 || !strings.Contains(w.Body.String(), field) {
			t.Errorf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	// Stored: a fresh service reads the saved settings.
	raw, ok, err := r.db.Setting(stacklight.SettingsKey)
	if err != nil || !ok {
		t.Fatalf("not stored: %v %v", ok, err)
	}
	var s stacklight.Settings
	json.Unmarshal(raw, &s)
	if s.Lamps != 4 {
		t.Fatalf("stored: %s", raw)
	}
	// The preview computes with a draft and saves nothing.
	w = r.do("POST", "/api/stacklight/preview", `{"lamps":3}`)
	r.want(w, 200)
	pv := decode[struct {
		Estate stacklight.Tower `json:"estate"`
	}](t, w)
	if len(pv.Estate.Lamps) != 3 {
		t.Fatalf("preview: %+v", pv)
	}
	if again := decode[map[string]any](t, r.do("GET", "/api/settings/stacklight", "")); again["lamps"] != float64(4) {
		t.Fatalf("preview saved: %v", again)
	}
}

func TestStackLightOffWithoutService(t *testing.T) {
	r := newRig(t, nil)
	r.want(r.do("GET", "/api/settings/stacklight", ""), 503)
	r.want(r.do("GET", "/api/stacklight", ""), 503)
}

// Saving a broker that is not an MQTT broker integration is refused with a
// 400 that names the field.
func TestStackLightSettingsRefuseAMissingBroker(t *testing.T) {
	brokerref.SetCheck(func(id string) bool { return id == "edge" })
	t.Cleanup(func() { brokerref.SetCheck(nil) })
	r, _ := withLight(t)
	w := r.do("PUT", "/api/settings/stacklight", `{"broker":"nope"}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "broker") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	r.want(r.do("PUT", "/api/settings/stacklight", `{"broker":"edge"}`), 200)
}
