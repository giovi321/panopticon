package state

import (
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func TestParseValue(t *testing.T) {
	cases := []struct {
		raw  string
		hint Kind
		kind Kind
		num  *float64
	}{
		{"42.5", "", KindNumber, f(42.5)},
		{" 7 ", "", KindNumber, f(7)},
		{"ON", "", KindBool, f(1)},
		{"off", KindBool, KindBool, f(0)},
		{"ON", KindBool, KindBool, f(1)},
		{"degraded", "", KindText, nil},
		{"12", KindText, KindText, nil},
		{"unknown", KindNumber, KindNumber, nil},
		{"NaN", "", KindText, nil},
	}
	for _, c := range cases {
		_, n, k := ParseValue(c.raw, c.hint)
		if k != c.kind || (n == nil) != (c.num == nil) || (n != nil && *n != *c.num) {
			t.Errorf("ParseValue(%q, %q) = %v %v, want %v %v", c.raw, c.hint, deref(n), k, deref(c.num), c.kind)
		}
	}
}

func TestNodeStateFollowsTimeAndAvailability(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)}
	s := New(c.now, 5*time.Minute)
	s.EnsureNode("orion", "host", "server-status")
	if got := s.Hosts()[0].State; got != "unknown" {
		t.Fatalf("before any value: %s, want unknown", got)
	}
	s.Observe(Observation{Node: "orion", Key: "cpu_usage", Raw: "12.34", At: c.now()})
	if h := s.Hosts()[0]; h.State != "up" || *h.CPU != 12.3 {
		t.Fatalf("after a value: %s cpu %v", h.State, deref(h.CPU))
	}
	c.advance(5 * time.Minute)
	if got := s.Hosts()[0].State; got != "up" {
		t.Fatalf("at exactly the stale time: %s, want up", got)
	}
	c.advance(time.Second)
	if got := s.Hosts()[0].State; got != "stale" {
		t.Fatalf("past the stale time: %s, want stale", got)
	}
	s.SetAvailability("orion", "server-status", false)
	if got := s.Hosts()[0].State; got != "down" {
		t.Fatalf("offline: %s, want down", got)
	}
	s.SetAvailability("orion", "server-status", true)
	s.Observe(Observation{Node: "orion", Key: "cpu_usage", Raw: "3", At: c.now()})
	if got := s.Hosts()[0].State; got != "up" {
		t.Fatalf("back online: %s, want up", got)
	}
}

func TestRetainedValueDoesNotLookFresh(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)}
	s := New(c.now, 5*time.Minute)
	s.EnsureNode("wren", "host", "server-status")
	s.Observe(Observation{Node: "wren", Key: "memory_used", Raw: "40"}) // no time: retained
	h := s.Hosts()[0]
	if h.State != "unknown" || !h.LastSeen.IsZero() || *h.Mem != 40 {
		t.Fatalf("retained: state %s lastSeen %v mem %v", h.State, h.LastSeen, deref(h.Mem))
	}
	// The heartbeat value carries its own time and may move last seen.
	s.Heartbeat("wren", c.now().Add(-time.Hour))
	if got := s.Hosts()[0].State; got != "stale" {
		t.Fatalf("hour-old heartbeat: %s, want stale", got)
	}
	// A heartbeat from the future beyond a minute of skew is refused.
	s.Heartbeat("wren", c.now().Add(time.Hour))
	if got := s.Hosts()[0].State; got != "stale" {
		t.Fatalf("future heartbeat accepted: %s", got)
	}
}

func TestHostSummaryTakesWorstDiskAndHottestSensor(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)}
	s := New(c.now, 5*time.Minute)
	s.EnsureNode("orion", "host", "server-status")
	for k, v := range map[string]string{
		"fs_usage/root": "61", "fs_usage/data": "88.04", "fs_used_bytes/root": "999999",
		"temperature/coretemp-core-0": "44", "temperature/nvme-composite": "51.5",
		"memory_used": "48",
	} {
		s.Observe(Observation{Node: "orion", Key: k, Raw: v, At: c.now()})
	}
	h := s.Hosts()[0]
	if *h.Disk != 88 || *h.TempC != 51.5 || *h.Mem != 48 || h.CPU != nil || h.Items != 6 {
		t.Fatalf("summary: disk %v temp %v mem %v cpu %v items %d", deref(h.Disk), deref(h.TempC), deref(h.Mem), deref(h.CPU), h.Items)
	}
}

func TestMetaReparsesValueAndDirtyIsTakenOnce(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)}
	s := New(c.now, 5*time.Minute)
	s.Observe(Observation{Node: "n", Key: "uptime", Raw: "123", At: c.now()})
	s.SetItemMeta("n", "uptime", "x", Meta{Name: "Uptime", Unit: "s", Kind: KindText})
	it := s.Items("n")[0]
	if it.Kind != KindText || it.Num != nil || it.Name != "Uptime" {
		t.Fatalf("meta: %+v", it)
	}
	nodes, items := s.TakeDirty()
	if len(nodes) != 1 || len(items) != 1 {
		t.Fatalf("dirty: %d nodes %d items", len(nodes), len(items))
	}
	if nodes, items = s.TakeDirty(); len(nodes)+len(items) != 0 {
		t.Fatalf("second take not empty")
	}
}

func TestSubscribeCoalesces(t *testing.T) {
	s := New(time.Now, time.Minute)
	ch, cancel := s.Subscribe()
	defer cancel()
	for i := 0; i < 5; i++ {
		s.Observe(Observation{Node: "n", Key: "k", Raw: "1", At: time.Now()})
	}
	<-ch
	select {
	case <-ch:
		t.Fatal("five changes gave more than one pending signal")
	default:
	}
}

func f(v float64) *float64 { return &v }

func deref(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestForgetRemovesNodeItemsAndDirtyEntries(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)}
	s := New(c.now, 5*time.Minute)
	s.Observe(Observation{Node: "a", Key: "cpu_usage", Raw: "1", At: c.now()})
	s.Observe(Observation{Node: "b", Key: "cpu_usage", Raw: "2", At: c.now()})
	if !s.Forget("a") || s.Forget("a") {
		t.Fatal("Forget must report true once, then false")
	}
	if len(s.Nodes()) != 1 || len(s.Items("")) != 1 {
		t.Fatalf("left: %d nodes %d items", len(s.Nodes()), len(s.Items("")))
	}
	n, i := s.TakeDirty()
	if len(n) != 1 || len(i) != 1 || n[0].ID != "b" {
		t.Fatalf("dirty after forget: %v %v", n, i)
	}
}

func TestHostsLeaveOutUnreportedHostsWithoutItems(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)}
	s := New(c.now, 5*time.Minute)
	// Imported hosts no source reports: one bare, one that has an item.
	s.PutNode(Node{ID: "spareswitch", Name: "spareswitch", Kind: "host", Origin: OriginManual})
	s.PutNode(Node{ID: "scoter", Name: "scoter", Kind: "host", Origin: OriginManual})
	s.Load([]Node{{ID: "phone1", Name: "phone1", Kind: "host", Origin: OriginManual}}, []Item{{ID: ItemID("phone1", "battery"), Node: "phone1", Key: "battery"}})
	// An imported host that only the probes reach stays off the fleet.
	s.PutNode(Node{ID: "teal", Name: "teal", Kind: "host", Address: "192.0.2.9", Origin: OriginManual})
	s.Observe(Observation{Node: "teal", Key: "probe/tcp22/up", Raw: "0", Source: SourceProbe, At: c.now()})
	// A reported host with no items yet still belongs in the fleet.
	s.EnsureNode("orion", "host", "server-status")
	// A manual host a source then reports becomes reported.
	s.Observe(Observation{Node: "scoter", Key: "cpu_usage", Raw: "5", At: c.now()})
	var got []string
	for _, h := range s.Hosts() {
		got = append(got, h.ID)
	}
	want := []string{"orion", "phone1", "scoter"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("hosts %v, want %v", got, want)
	}
	if len(s.Nodes()) != 5 {
		t.Fatalf("nodes: %d, want all 5 kept", len(s.Nodes()))
	}
}

func TestLastIngestByPath(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	s := New(func() time.Time { return now }, time.Minute)
	if got := s.LastIngestByPath(); len(got) != 0 {
		t.Fatalf("before any value: %v", got)
	}
	s.SetAvailability("h", "server-status", true)
	now = now.Add(time.Minute)
	s.Observe(Observation{Node: "h", Key: "k", Source: "webhook:ha", Raw: "1"})
	now = now.Add(time.Minute)
	s.Observe(Observation{Node: "h", Key: "k2", Source: "webhook:other", Raw: "1"})
	s.Observe(Observation{Node: "h", Key: "p", Source: SourceProbe, Raw: "1"})
	got := s.LastIngestByPath()
	base := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	if len(got) != 3 || !got["mqtt"].Equal(base) || !got["webhook"].Equal(base.Add(2*time.Minute)) || !got["probe"].Equal(base.Add(2*time.Minute)) {
		t.Fatalf("by path = %v", got)
	}
}

func TestForgetDropsTheAgentConfig(t *testing.T) {
	st := New(time.Now, time.Minute)
	st.EnsureNode("host1", "host", "server-status")
	st.SetAgentConfig("host1", []byte(`{}`), time.Now())
	st.Forget("host1")
	if _, ok := st.AgentConfigOf("host1"); ok {
		t.Fatal("config kept after Forget")
	}
}
