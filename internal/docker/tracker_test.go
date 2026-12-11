package docker

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }
func newClock() *clock                   { return &clock{t: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)} }
func ptr[T any](v T) *T                  { return &v }
func itemOf(st *state.State, node, key string) (state.Item, bool) {
	for _, it := range st.Items(node) {
		if it.Key == key {
			return it, true
		}
	}
	return state.Item{}, false
}

type fakeLinks struct {
	links  map[string]string // from -> "type>to"
	manual map[string]bool
	bound  map[string]bool
}

func (f *fakeLinks) DockerParent(from, typ, to string) (bool, error) {
	v := typ + ">" + to
	if f.links[from] == v {
		return false, nil
	}
	f.links[from] = v
	return true, nil
}
func (f *fakeLinks) HasManualLink(id string) bool { return f.manual[id] }
func (f *fakeLinks) HasBindings(node, _ string) (bool, error) {
	return f.bound[node], nil
}

type rig struct {
	c         *clock
	st        *state.State
	links     *fakeLinks
	tr        *Tracker
	forgotten []string
}

func newRig() *rig {
	r := &rig{c: newClock(), links: &fakeLinks{links: map[string]string{}, manual: map[string]bool{}, bound: map[string]bool{}}}
	r.st = state.New(r.c.now, 5*time.Minute)
	r.tr = &Tracker{State: r.st, Map: r.links, Now: r.c.now, Forget: func(id string) error {
		r.forgotten = append(r.forgotten, id)
		r.st.Forget(id)
		return nil
	}}
	r.hostUp("nimbus")
	return r
}

// hostUp sends a fresh value for the host, as its agent does every cycle.
func (r *rig) hostUp(host string) {
	r.st.Observe(state.Observation{Node: host, Key: "cpu_usage", Source: "server-status", Raw: "3", At: r.c.now()})
}

type ac struct {
	Name    string `json:"name"`
	Image   string `json:"image"`
	State   string `json:"state"`
	Health  string `json:"health"`
	Project string `json:"project,omitempty"`
	Update  bool   `json:"update,omitempty"`
}

func attrs(omitted int, cs ...ac) []byte {
	m := map[string]any{"containers": cs}
	if omitted > 0 {
		m["omitted"] = omitted
	}
	b, _ := json.Marshal(m)
	return b
}

var mediaList = []ac{
	{Name: "navidrome", Image: "navidrome/navidrome", State: "running", Health: "healthy", Project: "media"},
	{Name: "toolbox-paperless-1", Image: "paperless", State: "running", Project: "toolbox", Update: true},
	{Name: "toolbox-gitea-1", Image: "gitea", State: "restarting", Project: "toolbox"},
	{Name: "certbot", Image: "certbot", State: "exited"},
}

func TestIDs(t *testing.T) {
	if got := ContainerID("nimbus", "Toolbox-Paperless-1"); got != "nimbus.toolbox-paperless-1" {
		t.Fatalf("ContainerID = %q", got)
	}
	if got := StackID("nimbus", "toolbox"); got != "nimbus.stack.toolbox" {
		t.Fatalf("StackID = %q", got)
	}
	if got := ContainerID("h", "a b+c"); got != "h.a-b-c" {
		t.Fatalf("ContainerID with odd characters = %q", got)
	}
	long := strings.Repeat("x", 80)
	id := ContainerID("nimbus", long)
	if len(id) > 64 || !strings.HasPrefix(id, "nimbus.xxx") {
		t.Fatalf("long id %q (%d)", id, len(id))
	}
	if id != ContainerID("nimbus", long) || id == ContainerID("nimbus", long+"y") {
		t.Fatalf("long ids are not stable and distinct")
	}
	ids := containerIDs("h", []string{"app", "App", "APP"})
	if ids["app"] != "h.app" || ids["App"] == "h.app" || ids["App"] == ids["APP"] || !strings.HasPrefix(ids["App"], "h.app-") {
		t.Fatalf("collisions: %v", ids)
	}
}

func TestAttributesBuildNodesItemsAndLinks(t *testing.T) {
	r := newRig()
	r.tr.Attributes("nimbus", attrs(0, mediaList...), false)

	n, ok := r.st.Node("nimbus.toolbox-gitea-1")
	if !ok || n.Kind != "container" || n.Name != "toolbox-gitea-1" || n.Parent != "nimbus" || n.Source != Source {
		t.Fatalf("container node %+v", n)
	}
	s, ok := r.st.Node("nimbus.stack.toolbox")
	if !ok || s.Kind != "stack" || s.Name != "toolbox" {
		t.Fatalf("stack node %+v", s)
	}
	want := map[string]string{
		"nimbus.toolbox-gitea-1": "member_of>nimbus.stack.toolbox",
		"nimbus.navidrome":       "member_of>nimbus.stack.media",
		"nimbus.stack.toolbox":   "runs_on>nimbus",
		"nimbus.certbot":         "runs_on>nimbus",
	}
	for from, v := range want {
		if r.links.links[from] != v {
			t.Errorf("link of %s = %q, want %q", from, r.links.links[from], v)
		}
	}
	if it, _ := itemOf(r.st, "nimbus.toolbox-gitea-1", KeyRestarting); it.Num == nil || *it.Num != 1 {
		t.Errorf("restarting item %+v", it)
	}
	if it, _ := itemOf(r.st, "nimbus.navidrome", KeyHealthy); it.Num == nil || *it.Num != 1 {
		t.Errorf("healthy item %+v", it)
	}
	if _, ok := itemOf(r.st, "nimbus.toolbox-paperless-1", KeyHealthy); ok {
		t.Errorf("a container without a healthcheck has no healthy item")
	}
	if it, _ := itemOf(r.st, "nimbus.toolbox-paperless-1", KeyUpdate); it.Num == nil || *it.Num != 1 {
		t.Errorf("update item %+v", it)
	}
	if _, ok := itemOf(r.st, "nimbus.toolbox-paperless-1", KeyDown); ok {
		t.Errorf("without restart policy there is no down item")
	}
	if it, _ := itemOf(r.st, "nimbus.stack.toolbox", KeyStackState); it.Value != "degraded" {
		t.Errorf("stack state %q, want degraded (a member restarts)", it.Value)
	}
	// An exited container without restart policy is stopped: unknown, never down.
	c, _ := r.st.Node("nimbus.certbot")
	if got := r.st.NodeState(c); got != "unknown" {
		t.Errorf("exited one-shot reads %q, want unknown", got)
	}
	j, _ := r.st.Node("nimbus.navidrome")
	if got := r.st.NodeState(j); got != "up" {
		t.Errorf("running container reads %q", got)
	}
}

func TestComposeDownIsGoneNotDownAndComesBack(t *testing.T) {
	r := newRig()
	r.tr.Attributes("nimbus", attrs(0, mediaList...), false)
	r.c.advance(time.Minute)
	r.hostUp("nimbus")
	// docker compose down for toolbox: its containers leave the list.
	r.tr.Attributes("nimbus", attrs(0, mediaList[0], mediaList[3]), false)
	for _, id := range []string{"nimbus.toolbox-paperless-1", "nimbus.toolbox-gitea-1", "nimbus.stack.toolbox"} {
		n, _ := r.st.Node(id)
		if n.GoneSince.IsZero() {
			t.Fatalf("%s not gone", id)
		}
		if got := r.st.NodeState(n); got != "unknown" {
			t.Fatalf("%s reads %q, want unknown", id, got)
		}
	}
	if n, _ := r.st.Node("nimbus.navidrome"); !n.GoneSince.IsZero() {
		t.Fatalf("navidrome marked gone")
	}
	r.c.advance(time.Minute)
	r.hostUp("nimbus")
	r.tr.Attributes("nimbus", attrs(0, mediaList...), false)
	if n, _ := r.st.Node("nimbus.stack.toolbox"); !n.GoneSince.IsZero() {
		t.Fatalf("stack still gone after compose up")
	}
}

func TestNothingGoneFromIncompleteRetainedOrStaleHost(t *testing.T) {
	r := newRig()
	r.tr.Attributes("nimbus", attrs(0, mediaList...), false)
	gone := func() []string {
		var out []string
		for _, n := range r.st.Nodes() {
			if !n.GoneSince.IsZero() {
				out = append(out, n.ID)
			}
		}
		return out
	}
	r.tr.Attributes("nimbus", attrs(3, mediaList[0]), false) // omitted > 0
	r.tr.Attributes("nimbus", attrs(0, mediaList[0]), true)  // retained replay
	if g := gone(); len(g) > 0 {
		t.Fatalf("gone from an incomplete or retained list: %v", g)
	}
	r.c.advance(10 * time.Minute) // the host's agent went quiet: stale
	r.tr.Attributes("nimbus", attrs(0, mediaList[0]), false)
	if g := gone(); len(g) > 0 {
		t.Fatalf("gone while the host is stale: %v", g)
	}
	// Containers of a quiet host read unknown, not stale.
	n, _ := r.st.Node("nimbus.certbot")
	if got := r.st.NodeState(n); got != "unknown" {
		t.Fatalf("container of a stale host reads %q", got)
	}
}

func TestForgetAfterSevenDays(t *testing.T) {
	r := newRig()
	r.tr.Attributes("nimbus", attrs(0, mediaList...), false)
	// The owner placed paperless on the map: a manual edit.
	s, _ := r.st.Node("nimbus.toolbox-paperless-1")
	s.X, s.Y = ptr(10.0), ptr(20.0)
	r.st.PutNode(s)
	r.c.advance(time.Minute)
	r.hostUp("nimbus")
	r.tr.Attributes("nimbus", attrs(0, mediaList[0]), false) // toolbox and certbot gone

	// Through the week, a day at a time: nothing is forgotten before 7 days.
	for d := 1; d < 7; d++ {
		r.c.advance(24 * time.Hour)
		if f, k := r.tr.Sweep(); len(f)+len(k) > 0 {
			t.Fatalf("day %d: swept early: forgotten %v kept %v", d, f, k)
		}
	}
	r.c.advance(23*time.Hour + 59*time.Minute)
	if f, _ := r.tr.Sweep(); len(f) > 0 {
		t.Fatalf("forgotten a minute early: %v", f)
	}
	r.c.advance(time.Minute)
	f, k := r.tr.Sweep()
	sort.Strings(f)
	wantF := []string{"nimbus.certbot", "nimbus.stack.toolbox", "nimbus.toolbox-gitea-1"}
	if fmt.Sprint(f) != fmt.Sprint(wantF) {
		t.Fatalf("forgotten %v, want %v", f, wantF)
	}
	if fmt.Sprint(k) != "[nimbus.toolbox-paperless-1]" {
		t.Fatalf("kept %v", k)
	}
	n, ok := r.st.Node("nimbus.toolbox-paperless-1")
	if !ok || n.Origin != state.OriginManual || !n.GoneSince.IsZero() {
		t.Fatalf("edited node not kept as manual: %+v", n)
	}
	if _, ok := r.st.Node("nimbus.certbot"); ok {
		t.Fatalf("certbot still in the state")
	}
	if f, k := r.tr.Sweep(); len(f)+len(k) > 0 {
		t.Fatalf("second sweep did something: %v %v", f, k)
	}
	// A forgotten container that comes back is a new node again.
	r.hostUp("nimbus")
	r.tr.Attributes("nimbus", attrs(0, mediaList...), false)
	if n, ok := r.st.Node("nimbus.certbot"); !ok || n.Origin != state.OriginReported {
		t.Fatalf("certbot not back: %+v", n)
	}
	if n, _ := r.st.Node("nimbus.toolbox-paperless-1"); n.Origin != state.OriginReported || n.X == nil {
		t.Fatalf("kept node not reported again with its position: %+v", n)
	}
}

func TestManualLinkKeepsNode(t *testing.T) {
	r := newRig()
	r.tr.Attributes("nimbus", attrs(0, mediaList...), false)
	r.links.manual["nimbus.certbot"] = true
	r.hostUp("nimbus")
	r.tr.Attributes("nimbus", attrs(0, mediaList[:3]...), false)
	r.c.advance(DefaultForgetAfter)
	f, k := r.tr.Sweep()
	if len(f) != 0 || fmt.Sprint(k) != "[nimbus.certbot]" {
		t.Fatalf("forgotten %v kept %v", f, k)
	}
}

type tc struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Image         string            `json:"image"`
	State         string            `json:"state"`
	Health        string            `json:"health"`
	ExitCode      int               `json:"exit_code"`
	RestartPolicy string            `json:"restart_policy"`
	RestartCount  int               `json:"restart_count"`
	Project       string            `json:"project,omitempty"`
	OneOff        bool              `json:"oneoff"`
	Labels        map[string]string `json:"labels,omitempty"`
}

func topic(complete bool, cs ...tc) []byte {
	b, _ := json.Marshal(map[string]any{"v": 1, "at": "2026-12-08T10:00:00Z", "complete": complete, "containers": cs})
	return b
}

func TestTopicRestartPolicyDownAndCrashLoop(t *testing.T) {
	r := newRig()
	app := tc{ID: "aaa", Name: "nextcloud-app-1", Image: "nextcloud", State: "running", Health: "healthy", RestartPolicy: "unless-stopped", Project: "nextcloud"}
	job := tc{ID: "bbb", Name: "nextcloud-cron-1", Image: "nextcloud", State: "exited", RestartPolicy: "no", Project: "nextcloud"}
	r.tr.Topic("nimbus", topic(true, app, job), false)
	if it, _ := itemOf(r.st, "nimbus.nextcloud-app-1", KeyDown); it.Num == nil || *it.Num != 0 {
		t.Fatalf("down item of a running app %+v", it)
	}
	if it, _ := itemOf(r.st, "nimbus.nextcloud-cron-1", KeyDown); it.Num == nil || *it.Num != 0 {
		t.Fatalf("a stopped container with policy no is not down: %+v", it)
	}

	// Crash loop between polls: the state reads running each time, the
	// restart count climbs.
	for i := 1; i <= 3; i++ {
		r.c.advance(2 * time.Minute)
		r.hostUp("nimbus")
		app.RestartCount = i
		r.tr.Topic("nimbus", topic(true, app, job), false)
	}
	if it, _ := itemOf(r.st, "nimbus.nextcloud-app-1", KeyRestarting); it.Num == nil || *it.Num != 1 {
		t.Fatalf("3 restarts in 6 min do not read restarting: %+v", it)
	}
	// Quiet for more than the window: no longer restarting.
	for i := 0; i < 6; i++ {
		r.c.advance(2 * time.Minute)
		r.hostUp("nimbus")
		r.tr.Topic("nimbus", topic(true, app, job), false)
	}
	if it, _ := itemOf(r.st, "nimbus.nextcloud-app-1", KeyRestarting); it.Num == nil || *it.Num != 0 {
		t.Fatalf("still restarting after the window: %+v", it)
	}

	// The app crashes and stays down: down item, node down, stack down.
	app.State, app.ExitCode = "exited", 137
	r.tr.Topic("nimbus", topic(true, app, job), false)
	if it, _ := itemOf(r.st, "nimbus.nextcloud-app-1", KeyDown); it.Num == nil || *it.Num != 1 {
		t.Fatalf("down item %+v", it)
	}
	n, _ := r.st.Node("nimbus.nextcloud-app-1")
	if got := r.st.NodeState(n); got != "down" {
		t.Fatalf("crashed app reads %q", got)
	}
	s, _ := r.st.Node("nimbus.stack.nextcloud")
	if got := r.st.NodeState(s); got != "down" {
		t.Fatalf("stack reads %q, want down", got)
	}

	// Recreated: same name, new id: same node, restart history reset.
	app = tc{ID: "ccc", Name: "nextcloud-app-1", Image: "nextcloud", State: "running", RestartPolicy: "unless-stopped", Project: "nextcloud", RestartCount: 0}
	r.tr.Topic("nimbus", topic(true, app, job), false)
	if it, _ := itemOf(r.st, "nimbus.nextcloud-app-1", KeyID); it.Value != "ccc" {
		t.Fatalf("id item %+v", it)
	}
	if it, _ := itemOf(r.st, "nimbus.nextcloud-app-1", KeyRestarting); it.Num == nil || *it.Num != 0 {
		t.Fatalf("recreate reads as restarting: %+v", it)
	}
}

func TestTopicPreferredOverAttributes(t *testing.T) {
	r := newRig()
	r.tr.Topic("nimbus", topic(true, tc{ID: "a", Name: "web", State: "running", RestartPolicy: "always"}), false)
	// The attributes list of the same agent says something else: ignored.
	r.tr.Attributes("nimbus", attrs(0, ac{Name: "web", State: "exited"}, ac{Name: "other", State: "running"}), false)
	if _, ok := r.st.Node("nimbus.other"); ok {
		t.Fatalf("attributes used while the topic is fresh")
	}
	// The agent stops sending the topic (downgraded): after the fresh time
	// the attributes count again.
	r.c.advance(DefaultTopicFresh)
	r.hostUp("nimbus")
	r.tr.Attributes("nimbus", attrs(0, ac{Name: "web", State: "running"}, ac{Name: "other", State: "running"}), false)
	if _, ok := r.st.Node("nimbus.other"); !ok {
		t.Fatalf("attributes not used after the topic went quiet")
	}
}

func TestTopicIncompleteAndUnknownVersion(t *testing.T) {
	r := newRig()
	r.tr.Topic("nimbus", topic(true, tc{ID: "a", Name: "web", State: "running"}, tc{ID: "b", Name: "db", State: "running"}), false)
	r.tr.Topic("nimbus", topic(false, tc{ID: "a", Name: "web", State: "running"}), false)
	if n, _ := r.st.Node("nimbus.db"); !n.GoneSince.IsZero() {
		t.Fatalf("gone from complete=false")
	}
	r.tr.Topic("nimbus", []byte(`{"v":2,"complete":true,"containers":[]}`), false)
	if n, _ := r.st.Node("nimbus.db"); !n.GoneSince.IsZero() {
		t.Fatalf("a v2 payload was read")
	}
}

func TestWatchFalseLabel(t *testing.T) {
	r := newRig()
	c := tc{ID: "a", Name: "batch", State: "exited", Health: "unhealthy", RestartPolicy: "always", ExitCode: 1,
		Labels: map[string]string{"panopticon.watch": "false"}}
	r.tr.Topic("nimbus", topic(true, c), false)
	for _, k := range []string{KeyHealthy, KeyRestarting, KeyDown} {
		if _, ok := itemOf(r.st, "nimbus.batch", k); ok {
			t.Errorf("unwatched container has %s", k)
		}
	}
	n, _ := r.st.Node("nimbus.batch")
	if got := r.st.NodeState(n); got != "unknown" {
		t.Errorf("unwatched stopped container reads %q", got)
	}
}

func TestEntitiesAndBindingSuggestions(t *testing.T) {
	r := newRig()
	// A hand-made service node named like a compose project, and one named
	// like a container.
	r.st.PutNode(state.Node{ID: "toolbox", Name: "Toolbox", Kind: "service", Origin: state.OriginManual})
	r.st.PutNode(state.Node{ID: "jf", Name: "Navidrome", Kind: "service", Origin: state.OriginManual})
	r.tr.Attributes("nimbus", attrs(0, mediaList...), false)
	r.tr.Attributes("nimbus", attrs(0, mediaList...), false) // no duplicates

	sg := r.tr.Suggestions()
	got := []string{}
	for _, s := range sg {
		got = append(got, s.Node+">"+s.Entity)
	}
	want := "[jf>nimbus.navidrome toolbox>nimbus.stack.toolbox]"
	if fmt.Sprint(got) != want {
		t.Fatalf("suggestions %v, want %s", got, want)
	}
	// The manual nodes stay as they are: no merge, no duplicate id.
	if n, _ := r.st.Node("toolbox"); n.Origin != state.OriginManual || n.Kind != "service" {
		t.Fatalf("manual node changed: %+v", n)
	}
	r.tr.DropSuggestion("jf", "nimbus.navidrome")
	if len(r.tr.Suggestions()) != 1 {
		t.Fatalf("dropped suggestion still listed")
	}

	es := Entities(r.st)
	byID := map[string]Entity{}
	for _, e := range es {
		byID[e.ID] = e
	}
	p := byID["nimbus.toolbox-gitea-1"]
	if p.Kind != "container" || p.Host != "nimbus" || p.Project != "toolbox" || p.Docker != "restarting" || p.State != "up" {
		t.Fatalf("entity %+v", p)
	}
	s := byID["nimbus.stack.toolbox"]
	if s.Kind != "stack" || s.Project != "toolbox" || s.Docker != "degraded" {
		t.Fatalf("stack entity %+v", s)
	}
	if len(es) != 6 {
		t.Fatalf("%d entities", len(es))
	}
}

func TestBoundNodeNeverForgotten(t *testing.T) {
	r := newRig()
	r.tr.Attributes("nimbus", attrs(0, mediaList...), false)
	r.links.bound["nimbus.certbot"] = true
	r.hostUp("nimbus")
	r.tr.Attributes("nimbus", attrs(0, mediaList[:3]...), false)
	for d := 1; d < 7; d++ {
		r.c.advance(24 * time.Hour)
		if f, k := r.tr.Sweep(); len(f)+len(k) > 0 {
			t.Fatalf("day %d: swept early: forgotten %v kept %v", d, f, k)
		}
	}
	r.c.advance(24 * time.Hour)
	f, k := r.tr.Sweep()
	for _, id := range f {
		if id == "nimbus.certbot" {
			t.Fatalf("bound node forgotten: %v", f)
		}
	}
	if fmt.Sprint(k) != "[nimbus.certbot]" {
		t.Fatalf("kept %v, forgotten %v", k, f)
	}
	if n, ok := r.st.Node("nimbus.certbot"); !ok || n.Origin != state.OriginManual {
		t.Fatalf("bound node not kept as manual: %+v %v", n, ok)
	}
}
