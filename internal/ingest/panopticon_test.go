package ingest

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

// clockSS is a ServerStatus on a clock the test moves.
type clockSS struct {
	*ServerStatus
	st  *state.State
	now *time.Time
}

func newClockSS() clockSS {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	p := &now
	clock := func() time.Time { return *p }
	st := state.New(clock, 5*time.Minute)
	return clockSS{&ServerStatus{Base: "server-status", Discovery: "homeassistant", State: st, Now: clock}, st, p}
}

func (c clockSS) advance(d time.Duration) { *c.now = c.now.Add(d) }

func (c clockSS) live(topic, payload string) { c.Handle(topic, []byte(payload), false) }

func (c clockSS) nodeState(id string) string {
	n, ok := c.st.Node(id)
	if !ok {
		return "missing"
	}
	return c.st.NodeState(n)
}

// Payloads below copy the shapes server-status-go publishes
// (internal/panopticon/panopticon.go in that repository).
const manifestWeb = `{"v":1,"agent":"server-status","version":"v1.5.0","node":"web-vm","hostname":"web-vm",
 "kind":"vm","parent":"hyper","address":"192.0.2.10","tags":["web","edge"],"doc":"hosts/web-vm.md",
 "interval":60,"boot":"2026-12-07T09:58:00Z","started":"2026-12-07T09:58:30Z",
 "commands":["refresh","restart","update"],"features":["containers"],"at":"2026-12-07T09:58:31Z","future_field":{"x":1}}`

func TestManifestRecordsTheAgent(t *testing.T) {
	c := newClockSS()
	c.Handle("server-status/web-vm/panopticon/manifest", []byte(manifestWeb), true)

	a, ok := c.st.Agent("web-vm")
	if !ok {
		t.Fatal("no agent record")
	}
	if a.Version != "v1.5.0" || a.Kind != "vm" || a.IntervalSeconds != 60 || a.StaleAfterSeconds != 180 ||
		a.Address != "192.0.2.10" || len(a.Tags) != 2 || len(a.Commands) != 3 ||
		len(a.Features) != 1 || a.Features[0] != "containers" {
		t.Fatalf("agent %+v", a)
	}
	if b, ok := c.st.LastBoot("web-vm"); !ok || !b.Equal(time.Date(2026, 12, 7, 9, 58, 0, 0, time.UTC)) {
		t.Fatalf("last boot %v %v", b, ok)
	}
	n, _ := c.st.Node("web-vm")
	if n.Parent != "hyper" || n.Kind != "host" {
		t.Fatalf("node %+v", n)
	}
	// The manifest is no item, and it is no sighting.
	if items := c.st.Items("web-vm"); len(items) != 0 {
		t.Fatalf("items %+v", items)
	}
	if !n.LastSeen.IsZero() {
		t.Fatalf("manifest moved last seen: %v", n.LastSeen)
	}
}

func TestManifestOfAnUnknownVersionIsIgnored(t *testing.T) {
	c := newClockSS()
	c.Handle("server-status/web-vm/panopticon/manifest", []byte(`{"v":2,"interval":10}`), true)
	c.Handle("server-status/web-vm/panopticon/manifest", []byte(`not json`), true)
	c.Handle("server-status/web-vm/panopticon/manifest", []byte(`{"interval":10}`), true)
	if _, ok := c.st.Agent("web-vm"); ok {
		t.Fatal("recorded a payload outside the contract")
	}
}

// The per-host stale time comes from the interval: an agent publishing every
// 10 minutes is up 20 minutes after its last value, where the global 5m
// would call it stale; one publishing every 20 s is stale after the 60 s
// floor.
func TestStaleTimeFollowsTheInterval(t *testing.T) {
	c := newClockSS()
	c.live("server-status/slow/panopticon/manifest", `{"v":1,"node":"slow","kind":"host","interval":600}`)
	c.live("server-status/slow/cpu_usage", "3")
	c.live("server-status/fast/panopticon/manifest", `{"v":1,"node":"fast","kind":"host","interval":20}`)
	c.live("server-status/fast/cpu_usage", "3")
	c.live("server-status/plain/cpu_usage", "3")

	c.advance(61 * time.Second)
	if c.nodeState("fast") != "stale" || c.nodeState("slow") != "up" || c.nodeState("plain") != "up" {
		t.Fatalf("after 61s: fast %s slow %s plain %s", c.nodeState("fast"), c.nodeState("slow"), c.nodeState("plain"))
	}
	c.advance(20 * time.Minute) // 21m01s since the values
	if c.nodeState("slow") != "up" || c.nodeState("plain") != "stale" {
		t.Fatalf("after 21m: slow %s plain %s", c.nodeState("slow"), c.nodeState("plain"))
	}
	c.advance(10 * time.Minute) // past 30m
	if c.nodeState("slow") != "stale" {
		t.Fatalf("after 31m: slow %s", c.nodeState("slow"))
	}
}

// A clean stop announces itself: the offline after a shutdown event reads
// unknown for the shutdown grace, then down when the host did not come back.
func TestPlannedShutdownIsNoOutage(t *testing.T) {
	c := newClockSS()
	c.st.SetShutdownGrace(10 * time.Minute)
	c.live("server-status/web-vm/availability", "online")
	c.live("server-status/web-vm/cpu_usage", "3")
	c.live("server-status/web-vm/panopticon/event", `{"v":1,"event":"shutdown","at":"2026-12-07T10:00:00Z","system":true}`)
	c.live("server-status/web-vm/availability", "offline")

	if s := c.nodeState("web-vm"); s != "unknown" {
		t.Fatalf("right after a planned shutdown: %s", s)
	}
	a, _ := c.st.Agent("web-vm")
	if a.ShutdownAt.IsZero() || !a.ShutdownSystem {
		t.Fatalf("agent %+v", a)
	}
	c.advance(9*time.Minute + 59*time.Second)
	if s := c.nodeState("web-vm"); s != "unknown" {
		t.Fatalf("inside the grace: %s", s)
	}
	c.advance(time.Second)
	if s := c.nodeState("web-vm"); s != "down" {
		t.Fatalf("grace over, host not back: %s", s)
	}

	// It comes back: start, online, values. The next outage without a
	// shutdown event (the broker's last will) is down at once.
	c.live("server-status/web-vm/panopticon/event", `{"v":1,"event":"start","at":"2026-12-07T10:11:00Z","boot":"2026-12-07T10:10:20Z","started":"2026-12-07T10:10:50Z","version":"v1.5.0"}`)
	c.live("server-status/web-vm/availability", "online")
	c.live("server-status/web-vm/cpu_usage", "4")
	if s := c.nodeState("web-vm"); s != "up" {
		t.Fatalf("back: %s", s)
	}
	if b, _ := c.st.LastBoot("web-vm"); !b.Equal(time.Date(2026, 12, 7, 10, 10, 20, 0, time.UTC)) {
		t.Fatalf("boot %v", b)
	}
	c.live("server-status/web-vm/availability", "offline")
	if s := c.nodeState("web-vm"); s != "down" {
		t.Fatalf("crash: %s", s)
	}
}

// An online clears a shutdown whose start event got lost.
func TestOnlineEndsAPlannedShutdown(t *testing.T) {
	c := newClockSS()
	c.live("server-status/h/panopticon/event", `{"v":1,"event":"shutdown","at":"2026-12-07T10:00:00Z","system":false}`)
	c.live("server-status/h/availability", "online")
	c.live("server-status/h/availability", "offline")
	if s := c.nodeState("h"); s != "down" {
		t.Fatalf("offline after an online that followed the shutdown: %s", s)
	}
}

func TestRetainedEventIsIgnored(t *testing.T) {
	c := newClockSS()
	c.live("server-status/h/availability", "online")
	c.Handle("server-status/h/panopticon/event", []byte(`{"v":1,"event":"shutdown","at":"2026-12-07T10:00:00Z"}`), true)
	c.live("server-status/h/availability", "offline")
	if s := c.nodeState("h"); s != "down" {
		t.Fatalf("a retained shutdown hid an outage: %s", s)
	}
}

func TestMaintenanceRequest(t *testing.T) {
	c := newClockSS()
	c.Handle("server-status/h/panopticon/maintenance",
		[]byte(`{"v":1,"on":true,"at":"2026-12-07T10:00:00Z","until":"2026-12-07T11:00:00Z","reason":"kernel upgrade"}`), true)
	req := c.st.AgentMaintenanceRequests()
	if m, ok := req["h"]; !ok || m.Reason != "kernel upgrade" || !m.Until.Equal(time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("requests %+v", req)
	}
	c.advance(time.Hour)
	if req := c.st.AgentMaintenanceRequests(); len(req) != 0 {
		t.Fatalf("past its end: %+v", req)
	}
	c.live("server-status/h/panopticon/maintenance", `{"v":1,"on":true,"at":"2026-12-07T11:00:00Z","until":"2026-12-07T12:00:00Z"}`)
	c.live("server-status/h/panopticon/maintenance", `{"v":1,"on":false,"at":"2026-12-07T11:05:00Z"}`)
	if req := c.st.AgentMaintenanceRequests(); len(req) != 0 {
		t.Fatalf("after off: %+v", req)
	}
	c.live("server-status/h/panopticon/maintenance", "") // purge
	if a, _ := c.st.Agent("h"); a.Maintenance != nil {
		t.Fatalf("after purge: %+v", a.Maintenance)
	}
}

func TestAttributesRideOnTheItem(t *testing.T) {
	c := newClockSS()
	c.live("server-status/h/systemd_failed_list", "backup.service")
	c.live("server-status/h/systemd_failed_list/attributes", `{"units":["backup.service"]}`)
	c.live("server-status/h/fs_usage/root/attributes", `["not","an","object"]`)
	items := map[string]state.Item{}
	for _, it := range c.st.Items("h") {
		items[it.Key] = it
	}
	var a struct{ Units []string }
	if err := json.Unmarshal(items["systemd_failed_list"].Attributes, &a); err != nil || len(a.Units) != 1 || a.Units[0] != "backup.service" {
		t.Fatalf("attributes %s: %v", items["systemd_failed_list"].Attributes, err)
	}
	if _, ok := items["systemd_failed_list/attributes"]; ok {
		t.Fatal("attributes became an item of their own")
	}
	if it, ok := items["fs_usage/root"]; ok && it.Attributes != nil {
		t.Fatalf("a non-object was stored: %s", it.Attributes)
	}
	c.live("server-status/h/systemd_failed_list/attributes", "")
	for _, it := range c.st.Items("h") {
		if it.Key == "systemd_failed_list" && it.Attributes != nil {
			t.Fatalf("not cleared: %s", it.Attributes)
		}
	}
}

func TestCommandResultIsRecorded(t *testing.T) {
	c := newClockSS()
	c.live("server-status/h/availability", "online")
	c.Handle("server-status/h/cmd/refresh/result", []byte(`{"ok":false,"message":"old"}`), true)
	if a, ok := c.st.Agent("h"); ok && a.LastCommand != nil {
		t.Fatal("a retained result was recorded")
	}
	c.live("server-status/h/cmd/refresh", "1") // our own request coming back
	c.live("server-status/h/cmd/refresh/result", `{"ok":true,"message":"refresh queued"}`)
	a, _ := c.st.Agent("h")
	if a.LastCommand == nil || a.LastCommand.Name != "refresh" || !a.LastCommand.OK || a.LastCommand.Message != "refresh queued" {
		t.Fatalf("last command %+v", a.LastCommand)
	}
	if items := c.st.Items("h"); len(items) != 0 {
		t.Fatalf("command topics became items: %+v", items)
	}
}

// An agent without the contract keeps the global stale time and has no
// agent record.
func TestAgentWithoutTheContract(t *testing.T) {
	c := newClockSS()
	c.live("server-status/old/cpu_usage", "1")
	if _, ok := c.st.Agent("old"); ok {
		t.Fatal("agent record without a contract message")
	}
	if d := c.st.StaleAfterFor("old"); d != 5*time.Minute {
		t.Fatalf("stale after %v", d)
	}
	if _, ok := c.st.LastBoot("old"); ok {
		t.Fatal("boot without an agent")
	}
}

type fakeMap struct{ got []state.AgentManifest }

func (f *fakeMap) ApplyManifest(node string, m state.AgentManifest) error {
	f.got = append(f.got, m)
	return nil
}

func TestManifestGoesToTheMap(t *testing.T) {
	c := newClockSS()
	f := &fakeMap{}
	c.Map = f
	c.Handle("server-status/web-vm/panopticon/manifest", []byte(manifestWeb), true)
	if len(f.got) != 1 || f.got[0].Parent != "hyper" || f.got[0].Doc != "hosts/web-vm.md" || f.got[0].Interval != time.Minute {
		t.Fatalf("map got %+v", f.got)
	}
	if got := c.CommandTopic("web-vm", "refresh"); got != "server-status/web-vm/cmd/refresh" {
		t.Fatalf("command topic %q", got)
	}
}

type fakeStorage struct {
	node     string
	payload  []byte
	retained bool
	calls    int
}

func (f *fakeStorage) Topic(node string, payload []byte, retained bool) {
	f.node, f.payload, f.retained = node, payload, retained
	f.calls++
}

func TestAgentStorageTopic(t *testing.T) {
	c := newClockSS()
	f := &fakeStorage{}
	c.Storage = f
	body := `{"v":1,"complete":true}`
	c.Handle("server-status/host1/panopticon/storage", []byte(body), true)
	if f.calls != 1 || f.node != "host1" || string(f.payload) != body || !f.retained {
		t.Fatalf("storage topic not handed over: %+v", f)
	}
	if _, ok := c.st.Node("host1"); !ok {
		t.Fatal("node host1 not created")
	}

	c2 := newClockSS()
	c2.Handle("server-status/host2/panopticon/storage", []byte(body), true)
	if _, ok := c2.st.Node("host2"); !ok {
		t.Fatal("node host2 not created with nil Storage")
	}
}
