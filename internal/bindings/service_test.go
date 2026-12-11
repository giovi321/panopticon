package bindings

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/state"
)

type memRepo struct {
	mu   sync.Mutex
	rows map[string]Row
}

func (m *memRepo) NodeBindings() ([]Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Row
	for _, r := range m.rows {
		out = append(out, r)
	}
	return out, nil
}

func (m *memRepo) PutNodeBinding(r Row) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[r.Node+"\x00"+r.Ref] = r
	return nil
}

func (m *memRepo) DeleteNodeBinding(node, ref string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.rows, node+"\x00"+ref)
	return nil
}

// fakeObjects stands in for the integrations manager.
type fakeObjects struct {
	mu   sync.Mutex
	objs []integrations.Object
}

func (f *fakeObjects) Objects() []integrations.Object {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]integrations.Object(nil), f.objs...)
}

func (f *fakeObjects) Decide(id string, ds []integrations.Decision, who string) ([]integrations.Binding, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, d := range ds {
		for i := range f.objs {
			o := &f.objs[i]
			if o.Instance != id || o.Ext != d.Ext {
				continue
			}
			switch d.Action {
			case "map":
				o.NodeID, o.State = d.Node, integrations.BindActive
			case "reset":
				o.NodeID, o.State = "", integrations.BindProposed
			}
		}
	}
	return nil, nil
}

type rig struct {
	t    *testing.T
	now  time.Time
	st   *state.State
	repo *memRepo
	objs *fakeObjects
	svc  *Service
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, now: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC), repo: &memRepo{rows: map[string]Row{}}, objs: &fakeObjects{}}
	r.st = state.New(func() time.Time { return r.now }, 5*time.Minute)
	reg := NewRegistry()
	for _, p := range []Provider{AgentHosts{r.st}, HostItems{r.st}, SystemdUnits{r.st}, Probes{r.st}, Docker{r.st}, Integrations{M: r.objs, St: r.st}} {
		if err := reg.Register(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := reg.Register(AgentHosts{r.st}); err == nil {
		t.Fatal("a second provider with the same id was accepted")
	}
	r.svc = New(r.repo, r.st, reg, func() time.Time { return r.now }, nil)
	if err := r.svc.Load(); err != nil {
		t.Fatal(err)
	}

	// An agent host with the failed-unit list, a manual service node, a
	// probe on a manual node, a container and an integration object.
	r.st.SetAvailability("marlin", state.SourceServerStatus, true)
	r.st.Heartbeat("marlin", r.now)
	r.st.Observe(state.Observation{Node: "marlin", Key: "systemd_failed_list", Source: state.SourceServerStatus, Raw: "", Kind: state.KindText, At: r.now})
	r.st.SetItemAttributes("marlin", "systemd_failed_list", state.SourceServerStatus, []byte(`{"units":["backup.service"]}`))
	r.st.Observe(state.Observation{Node: "marlin", Key: "fs_usage/root", Source: state.SourceServerStatus, Raw: "54", At: r.now})
	r.st.PutNode(state.Node{ID: "nextcloud", Name: "Nextcloud", Kind: "service"})
	r.st.PutNode(state.Node{ID: "mqtt", Name: "MQTT", Kind: "service"})
	r.st.Observe(state.Observation{Node: "mqtt", Key: "probe/tcp/up", Source: state.SourceProbe, Raw: "true", Kind: state.KindBool, At: r.now})
	r.st.SetAvailability("marlin.mosquitto", DockerSource, true)
	r.st.EnsureNode("marlin.mosquitto", "container", DockerSource)
	r.st.SetNodeInfo("marlin.mosquitto", "mosquitto", "marlin", DockerSource)
	r.st.Heartbeat("marlin.mosquitto", r.now)
	r.st.PutNode(state.Node{ID: "ups", Name: "UPS", Kind: "device"})
	r.objs.objs = []integrations.Object{
		{Binding: integrations.Binding{Ext: "dev-ups", ExtName: "UPS", ExtKind: "device", State: integrations.BindProposed,
			ProposedNode: "ups", Proposal: integrations.ProposeName}, Instance: "ha", InstanceName: "Home Assistant"},
		{Binding: integrations.Binding{Ext: "dev-plug", ExtName: "Plug", ExtKind: "device", State: integrations.BindIgnored},
			Instance: "ha", InstanceName: "Home Assistant"},
	}
	return r
}

func (r *rig) state(node string) string {
	r.t.Helper()
	n, ok := r.st.Node(node)
	if !ok {
		r.t.Fatalf("no node %s", node)
	}
	return r.st.NodeState(n)
}

func refsOf(bs []Binding) string {
	var out []string
	for _, b := range bs {
		out = append(out, b.Ref)
	}
	return strings.Join(out, ",")
}

func TestBindFollowAndUnbind(t *testing.T) {
	r := newRig(t)
	if got := r.state("nextcloud"); got != "unknown" {
		t.Fatalf("unbound manual node = %s", got)
	}
	bs, err := r.svc.Set("nextcloud", []string{"unit:marlin/nextcloud.service", "agent:marlin"}, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if refsOf(bs) != "agent:marlin,unit:marlin/nextcloud.service" {
		t.Fatalf("bindings %s", refsOf(bs))
	}
	if got := r.state("nextcloud"); got != "up" {
		t.Fatalf("bound node = %s, want up", got)
	}
	// The unit fails while its host is up: both rank as the agent, and
	// within one rank a down wins.
	r.st.SetItemAttributes("marlin", "systemd_failed_list", state.SourceServerStatus, []byte(`{"units":["nextcloud.service"]}`))
	if got := r.state("nextcloud"); got != "down" {
		t.Fatalf("failed unit on an up host = %s, want down", got)
	}
	if _, err := r.svc.Set("nextcloud", []string{"unit:marlin/nextcloud.service"}, "tester"); err != nil {
		t.Fatal(err)
	}
	if got := r.state("nextcloud"); got != "down" {
		t.Fatalf("failed unit = %s, want down", got)
	}
	// Stored in node_bindings, read back after a restart.
	svc2 := New(r.repo, r.st, r.svc.Registry(), func() time.Time { return r.now }, nil)
	if err := svc2.Load(); err != nil {
		t.Fatal(err)
	}
	bs, _ = svc2.Bindings("nextcloud")
	if refsOf(bs) != "unit:marlin/nextcloud.service" || bs[0].Stored != "node" || bs[0].State != "down" {
		t.Fatalf("after reload %+v", bs)
	}
	// Unbind everything: back to unknown.
	if _, err := r.svc.Set("nextcloud", nil, "tester"); err != nil {
		t.Fatal(err)
	}
	if got := r.state("nextcloud"); got != "unknown" || len(r.repo.rows) != 0 {
		t.Fatalf("after unbind %s, rows %d", got, len(r.repo.rows))
	}
}

func TestSetRefusesUnknownAndSelf(t *testing.T) {
	r := newRig(t)
	cases := map[string][]string{
		"no colon":          {"orion"},
		"no provider":       {"nope:x"},
		"missing entity":    {"agent:workbench"},
		"missing item":      {"item:marlin/nope"},
		"bad unit host":     {"unit:nowhere/x.service"},
		"control chars":     {"agent:a\x01"},
		"agent onto itself": {"agent:marlin"},
	}
	for name, refs := range cases {
		node := "nextcloud"
		if name == "agent onto itself" {
			node = "marlin"
		}
		if _, err := r.svc.Set(node, refs, "tester"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err %v, want ErrInvalid", name, err)
		}
	}
	if _, err := r.svc.Set("nope", nil, "tester"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown node: %v", err)
	}
}

func TestDisappearedEntityWarns(t *testing.T) {
	r := newRig(t)
	if _, err := r.svc.Set("mqtt", []string{"docker:marlin.mosquitto", "probe:mqtt/tcp"}, "tester"); err != nil {
		t.Fatal(err)
	}
	if got := r.state("mqtt"); got != "up" {
		t.Fatalf("mqtt = %s", got)
	}
	// The container is forgotten: the binding stays, marked missing.
	r.st.Forget("marlin.mosquitto")
	bs, _ := r.svc.Bindings("mqtt")
	var missing []string
	for _, b := range bs {
		if b.Missing {
			missing = append(missing, b.Ref)
		}
	}
	if strings.Join(missing, ",") != "docker:marlin.mosquitto" {
		t.Fatalf("missing %v", missing)
	}
	if sm := r.svc.Summary()["mqtt"]; sm.Bound != 2 || sm.Missing != 1 {
		t.Fatalf("summary %+v", sm)
	}
	// The probe still answers, so the node reads up.
	if got := r.state("mqtt"); got != "up" {
		t.Fatalf("mqtt after the container left = %s", got)
	}
	// Keeping a missing binding in a PUT is allowed; adding one is not.
	if _, err := r.svc.Set("mqtt", []string{"docker:marlin.mosquitto"}, "tester"); err != nil {
		t.Fatalf("keeping a missing binding: %v", err)
	}
}

func TestIntegrationBindingLivesInTheSource(t *testing.T) {
	r := newRig(t)
	// The inbox proposal shows as a suggestion on the node.
	sg := r.svc.Suggestions("ups")
	if len(sg) != 1 || sg[0].Ref != "integration:ha/dev-ups" || sg[0].Reason != "inbox" {
		t.Fatalf("suggestions %+v", sg)
	}
	bs, err := r.svc.Accept("ups", "integration:ha/dev-ups", "tester")
	if err != nil {
		t.Fatal(err)
	}
	if refsOf(bs) != "integration:ha/dev-ups" || bs[0].Stored != "source" {
		t.Fatalf("bindings %+v", bs)
	}
	if len(r.repo.rows) != 0 {
		t.Fatal("an integration binding was stored in node_bindings")
	}
	if o := r.objs.Objects()[0]; o.State != integrations.BindActive || o.NodeID != "ups" {
		t.Fatalf("object %+v", o)
	}
	if len(r.svc.Suggestions("ups")) != 0 {
		t.Fatal("a bound pair is still suggested")
	}
	// Unbinding puts it back in the inbox, not on another node.
	if _, err := r.svc.Set("ups", nil, "tester"); err != nil {
		t.Fatal(err)
	}
	if o := r.objs.Objects()[0]; o.State != integrations.BindProposed || o.NodeID != "" {
		t.Fatalf("object after unbind %+v", o)
	}
	// Gone in the source: the binding reads missing.
	if _, err := r.svc.Set("ups", []string{"integration:ha/dev-ups"}, "tester"); err != nil {
		t.Fatal(err)
	}
	r.objs.mu.Lock()
	r.objs.objs[0].State = integrations.BindGone
	r.objs.mu.Unlock()
	bs, _ = r.svc.Bindings("ups")
	if len(bs) != 1 || !bs[0].Missing {
		t.Fatalf("gone object %+v", bs)
	}
}

func TestSuggestionsExactMatchOnly(t *testing.T) {
	r := newRig(t)
	// A manual node named like the container and one like a failed unit.
	r.st.PutNode(state.Node{ID: "mosquitto", Name: "Mosquitto broker", Kind: "service"})
	r.st.PutNode(state.Node{ID: "backup", Name: "Backup job", Kind: "service"})
	r.st.PutNode(state.Node{ID: "mosq", Name: "mosq", Kind: "service"})
	got := map[string]string{}
	for _, s := range r.svc.Suggestions("") {
		got[s.Node] += s.Ref + "(" + s.Reason + ")"
	}
	want := map[string]string{
		"mosquitto": "docker:marlin.mosquitto(id)",
		"backup":    "unit:marlin/backup.service(id)",
		"ups":       "integration:ha/dev-ups(inbox)",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
	}
	if got["mosq"] != "" || got["marlin"] != "" {
		t.Fatalf("partial or reported match suggested: %v", got)
	}
	// A dismissed suggestion is not offered again.
	if err := r.svc.Dismiss("mosquitto", "docker:marlin.mosquitto", "tester"); err != nil {
		t.Fatal(err)
	}
	if len(r.svc.Suggestions("mosquitto")) != 0 {
		t.Fatal("dismissed suggestion offered again")
	}
	// Binding it anyway replaces the dismissal.
	if _, err := r.svc.Set("mosquitto", []string{"docker:marlin.mosquitto"}, "tester"); err != nil {
		t.Fatal(err)
	}
	if bs, _ := r.svc.Bindings("mosquitto"); len(bs) != 1 {
		t.Fatalf("bindings %+v", bs)
	}
}

func TestEntitiesPickerAndTypedUnit(t *testing.T) {
	r := newRig(t)
	if _, err := r.svc.Set("nextcloud", []string{"agent:marlin"}, "tester"); err != nil {
		t.Fatal(err)
	}
	groups := r.svc.Entities("", 50)
	ids := []string{}
	for _, g := range groups {
		ids = append(ids, g.Provider)
	}
	if strings.Join(ids, ",") != "agent,unit,item,docker,probe,integration" {
		t.Fatalf("group order %v", ids)
	}
	agent := groups[0].Entities
	if len(agent) != 1 || agent[0].State != "up" || strings.Join(agent[0].BoundTo, ",") != "nextcloud" {
		t.Fatalf("agent entities %+v", agent)
	}
	// A typed unit name is offered on every host that reports the list.
	for _, g := range r.svc.Entities("nextcloud.service", 50) {
		if g.Provider != "unit" {
			continue
		}
		if len(g.Entities) != 1 || g.Entities[0].Ref != "unit:marlin/nextcloud.service" || g.Entities[0].State != "unknown" || !g.Entities[0].NotReported {
			t.Fatalf("typed unit %+v", g.Entities)
		}
	}
	// The limit counts the rest.
	for _, g := range r.svc.Entities("", 1) {
		if g.Provider == "item" && (len(g.Entities) != 1 || g.More < 1) {
			t.Fatalf("limit: %+v", g)
		}
	}
}

func TestUnitReportedStates(t *testing.T) {
	r := newRig(t)
	const host = "marlin"
	refs := []string{"unit:" + host + "/backup.service", "unit:" + host + "/ghost.service"}
	for _, ref := range refs {
		if _, err := r.svc.Set("nextcloud", []string{ref}, "tester"); err != nil {
			t.Fatal(err)
		}
		bs, _ := r.svc.Bindings("nextcloud")
		b := bs[0]
		switch ref {
		case refs[0]:
			// Reported failed now.
			if b.State != "down" || b.NotReported || b.Missing {
				t.Fatalf("failed unit: %+v", b)
			}
		default:
			// Never reported: unknown, flagged, and the node does not read up.
			if b.State != "unknown" || !b.NotReported || b.Missing || b.Detail != "not reported by the agent" {
				t.Fatalf("never reported unit: %+v", b)
			}
			if got := r.state("nextcloud"); got != "unknown" {
				t.Fatalf("node = %s, want unknown", got)
			}
		}
	}
	// The failed unit recovers: known up, no flag.
	r.st.SetItemAttributes(host, "systemd_failed_list", state.SourceServerStatus, []byte(`{"units":[]}`))
	if _, err := r.svc.Set("nextcloud", []string{refs[0]}, "tester"); err != nil {
		t.Fatal(err)
	}
	bs, _ := r.svc.Bindings("nextcloud")
	if bs[0].State != "up" || bs[0].NotReported {
		t.Fatalf("recovered unit: %+v", bs[0])
	}
	if got := r.state("nextcloud"); got != "up" {
		t.Fatalf("node = %s, want up", got)
	}
	// Switching to the unit the agent never reported puts the node back to
	// unknown.
	if _, err := r.svc.Set("nextcloud", []string{refs[1]}, "tester"); err != nil {
		t.Fatal(err)
	}
	if got := r.state("nextcloud"); got != "unknown" {
		t.Fatalf("node with unit never reported = %s, want unknown", got)
	}
}

func TestFollowGoesStaleWithFakeClock(t *testing.T) {
	r := newRig(t)
	// backup.service is in the list, so the agent reports it; it recovers.
	if _, err := r.svc.Set("nextcloud", []string{"unit:marlin/backup.service"}, "tester"); err != nil {
		t.Fatal(err)
	}
	r.st.SetItemAttributes("marlin", "systemd_failed_list", state.SourceServerStatus, []byte(`{"units":[]}`))
	if got := r.state("nextcloud"); got != "up" {
		t.Fatalf("= %s", got)
	}
	r.now = r.now.Add(4 * time.Minute)
	if got := r.state("nextcloud"); got != "up" {
		t.Fatalf("within the stale time = %s", got)
	}
	r.now = r.now.Add(2 * time.Minute)
	if got := r.state("nextcloud"); got != "stale" {
		t.Fatalf("past the stale time = %s", got)
	}
}

func TestExportAndForget(t *testing.T) {
	r := newRig(t)
	if _, err := r.svc.Set("nextcloud", []string{"agent:marlin"}, "tester"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Accept("ups", "integration:ha/dev-ups", "tester"); err != nil {
		t.Fatal(err)
	}
	b, err := r.svc.ExportYAML()
	if err != nil {
		t.Fatal(err)
	}
	want := "map:\n    bindings:\n        - node: nextcloud\n          refs:\n            - agent:marlin\n        - node: ups\n          refs:\n            - integration:ha/dev-ups\n"
	if string(b) != want {
		t.Fatalf("export:\n%s\nwant:\n%s", b, want)
	}
	r.st.Forget("nextcloud")
	r.svc.Forget("nextcloud")
	if _, ok := r.svc.Summary()["nextcloud"]; ok {
		t.Fatal("forgotten node still summarised")
	}
}

func TestParseRef(t *testing.T) {
	p, id, err := ParseRef("integration:ha/sensor:with:colons")
	if err != nil || p != "integration" || id != "ha/sensor:with:colons" {
		t.Fatalf("%s %s %v", p, id, err)
	}
	for _, bad := range []string{"", ":x", "Agent:x", "agent:", strings.Repeat("a", MaxRef) + ":x"} {
		if _, _, err := ParseRef(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
