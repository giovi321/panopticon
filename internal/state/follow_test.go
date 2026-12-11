package state

import (
	"testing"
	"time"
)

func TestFollowsReadBoundEntities(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}
	s := New(c.now, 5*time.Minute)
	s.PutNode(Node{ID: "nextcloud", Name: "Nextcloud", Kind: "service"})
	if got := s.NodeState(mustNode(t, s, "nextcloud")); got != "unknown" {
		t.Fatalf("manual node without bindings = %s, want unknown", got)
	}

	// The host's agent reports the failed-unit list.
	s.Observe(Observation{Node: "host", Key: "systemd_failed_list", Source: SourceServerStatus, Raw: "", Kind: KindText, At: c.t})
	s.SetItemAttributes("host", "systemd_failed_list", SourceServerStatus, []byte(`{"units":[]}`))
	s.SetFollows(map[string][]Follow{"nextcloud": {{Node: "host", Key: "systemd_failed_list", Unit: "nextcloud.service", Rank: RankFromSource}}})
	if got := s.NodeState(mustNode(t, s, "nextcloud")); got != "unknown" {
		t.Fatalf("unit never reported = %s, want unknown", got)
	}
	if s.UnitReported("host", "nextcloud.service") {
		t.Fatal("unit reported before it failed")
	}
	s.SetItemAttributes("host", "systemd_failed_list", SourceServerStatus, []byte(`{"units":["nextcloud.service"]}`))
	if got := s.NodeState(mustNode(t, s, "nextcloud")); got != "down" {
		t.Fatalf("unit failed = %s, want down", got)
	}
	// Reported failed once, then gone from the list: known up.
	s.SetItemAttributes("host", "systemd_failed_list", SourceServerStatus, []byte(`{"units":[]}`))
	if got := s.NodeState(mustNode(t, s, "nextcloud")); got != "up" {
		t.Fatalf("unit recovered = %s, want up", got)
	}
	s.SetItemAttributes("host", "systemd_failed_list", SourceServerStatus, []byte(`{"units":["nextcloud.service"]}`))

	// Past the stale time with no new value the item reads stale.
	c.advance(6 * time.Minute)
	if got := s.NodeState(mustNode(t, s, "nextcloud")); got != "stale" {
		t.Fatalf("after 6 min = %s, want stale", got)
	}
}

func TestFollowsPrecedence(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}
	s := New(c.now, 5*time.Minute)
	s.PutNode(Node{ID: "svc", Kind: "service"})
	// Agent host up; a probe says the service is down; an integration
	// node says up.
	s.SetAvailability("host", SourceServerStatus, true)
	s.Heartbeat("host", c.t)
	s.Observe(Observation{Node: "svc2", Key: "probe/https/up", Source: SourceProbe, Raw: "false", Kind: KindBool, At: c.t})
	s.SetAvailability("dev", SourceIntegrationPrefix+"ha", true)
	s.Heartbeat("dev", c.t)
	follows := []Follow{
		{Node: "dev", Rank: RankFromSource},
		{Node: "svc2", Key: "probe/https/up", Rank: RankFromSource},
		{Node: "host", Rank: RankFromSource},
	}
	s.SetFollows(map[string][]Follow{"svc": follows})
	if got := s.NodeState(mustNode(t, s, "svc")); got != "up" {
		t.Fatalf("agent up outranks probe down: got %s", got)
	}
	// The agent goes stale: the probe owns the state now.
	c.advance(6 * time.Minute)
	s.Observe(Observation{Node: "svc2", Key: "probe/https/up", Source: SourceProbe, Raw: "false", Kind: KindBool, At: c.t})
	s.Heartbeat("dev", c.t)
	if got := s.NodeState(mustNode(t, s, "svc")); got != "down" {
		t.Fatalf("stale agent, probe down: got %s, want down", got)
	}
	// Without the probe, the integration's up is used.
	s.SetFollows(map[string][]Follow{"svc": {follows[0], follows[2]}})
	if got := s.NodeState(mustNode(t, s, "svc")); got != "up" {
		t.Fatalf("stale agent, integration up: got %s, want up", got)
	}
	// An entity that no longer exists reads unknown, never up.
	s.SetFollows(map[string][]Follow{"svc": {{Node: "gone", Rank: RankFromSource}}})
	if got := s.NodeState(mustNode(t, s, "svc")); got != "unknown" {
		t.Fatalf("missing entity: got %s, want unknown", got)
	}
	st, r := s.FollowState(Follow{Node: "svc2", Key: "probe/https/up", Rank: RankFromSource})
	if st != "down" || r != RankProbe {
		t.Fatalf("FollowState = %s %d, want down %d", st, r, RankProbe)
	}
}

func mustNode(t *testing.T, s *State, id string) Node {
	t.Helper()
	n, ok := s.Node(id)
	if !ok {
		t.Fatalf("no node %s", id)
	}
	return n
}

// A guest switched off on purpose reads "off", also through a map node that
// follows it; a gone guest still reads unknown, and a later online report
// wins over it.
func TestOffAvailabilityReadsOff(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}
	s := New(c.now, 5*time.Minute)
	src := SourceIntegrationPrefix + "lab"
	s.PutNode(Node{ID: "svc", Kind: "service"})
	s.SetFollows(map[string][]Follow{"svc": {{Node: "vm", Rank: RankFromSource}}})
	if !s.SetAvailabilityValueRanked("vm", src, AvailOff) {
		t.Fatal("off refused")
	}
	if got := s.NodeState(mustNode(t, s, "vm")); got != "off" {
		t.Fatalf("vm = %s, want off", got)
	}
	if got := s.NodeState(mustNode(t, s, "svc")); got != "off" {
		t.Fatalf("followed = %s, want off", got)
	}
	s.SetAvailabilityRanked("vm", src, true)
	if got := s.NodeState(mustNode(t, s, "svc")); got == "off" {
		t.Fatalf("after start still %s", got)
	}
	s.SetAvailabilityValueRanked("vm", src, AvailOff)
	s.SetGone("vm", c.now())
	if got := s.NodeState(mustNode(t, s, "vm")); got != "unknown" {
		t.Fatalf("gone = %s, want unknown", got)
	}
}
