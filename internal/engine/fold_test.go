package engine_test

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
)

const settle = 180 * time.Second

// foldEnv is the sample home lab: the map imported from the copy of
// outage-dependencies.json in internal/topo/testdata, every probed host and
// every imported service and network node reporting, and availability rules
// for hosts (2 min raise, 1 min clear, as the default rule), services and
// networks.
type foldEnv struct {
	*env
	m       *topo.Map
	watched []string
	down    map[string]bool
	grace   time.Duration
}

var vms = []string{"pike", "marlin"}

func newFoldEnv(t *testing.T) *foldEnv {
	t.Helper()
	e := &foldEnv{env: &env{t: t, path: filepath.Join(t.TempDir(), "p.db"), now: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)}, down: map[string]bool{}}
	e.st = state.New(e.clock, stale)
	e.openFold()
	body, err := os.ReadFile(filepath.Join("..", "topo", "testdata", "outage-dependencies.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.Import(body); err != nil {
		t.Fatal(err)
	}
	for _, n := range e.st.Nodes() {
		probed := true
		for _, tag := range n.Tags {
			if tag == "probe:none" {
				probed = false
			}
		}
		if probed {
			e.watched = append(e.watched, n.ID)
		}
	}
	e.clearRules()
	for _, kind := range []string{"host", "service", "network"} {
		e.rule(engine.Rule{Name: kind + " unreachable", Type: engine.TypeAvailability,
			Selector: engine.Selector{Node: "*", Kinds: []string{kind}}, RaiseFor: "2m", ClearFor: "1m"})
	}
	e.advance(time.Minute) // everything up and fresh
	if ps := e.issues(true); len(ps) != 0 {
		t.Fatalf("issues before any outage: %+v", ps)
	}
	return e
}

// openFold opens the store, the map and an engine with folding on.
func (e *foldEnv) openFold() {
	e.t.Helper()
	db, err := store.Open(e.path)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { db.Close() })
	e.db = db
	m, err := topo.New(db, e.st, e.clock)
	if err != nil {
		e.t.Fatal(err)
	}
	e.m = m
	e.eng = engine.New(db, e.st, e.clock, stale, nil)
	e.eng.SetDeps(m, settle)
	// The map scenarios run without the boot grace; grace_test.go switches
	// it on.
	e.eng.SetBootGrace(e.grace)
	if err := e.eng.Load(); err != nil {
		e.t.Fatal(err)
	}
}

func (e *foldEnv) restartFold() {
	e.t.Helper()
	nodes, items := e.st.TakeDirty()
	if err := e.db.Save(nodes, items); err != nil {
		e.t.Fatal(err)
	}
	e.db.Close()
	e.openFold()
}

func (e *foldEnv) setDown(ids ...string) {
	for _, id := range ids {
		e.down[id] = true
	}
}

func (e *foldEnv) setUp(ids ...string) {
	for _, id := range ids {
		delete(e.down, id)
	}
}

// advance moves the clock in 15 s steps; at each step every watched node
// reports (online with a heartbeat, or offline when down) and the engine
// evaluates.
func (e *foldEnv) advance(d time.Duration) { e.advanceBy(d, step) }

func (e *foldEnv) advanceBy(d, by time.Duration) {
	e.t.Helper()
	for end := e.now.Add(d); e.now.Before(end); {
		e.now = e.now.Add(by)
		for _, id := range e.watched {
			if e.down[id] {
				e.st.SetAvailability(id, "test", false)
				continue
			}
			e.st.SetAvailability(id, "test", true)
			e.st.Observe(state.Observation{Node: id, Key: "last_seen", Source: "test", Raw: "1", At: e.now})
		}
		e.eng.Evaluate()
	}
}

func (e *foldEnv) open() []engine.Issue { return e.issues(false) }

func (e *foldEnv) only(node string) engine.Issue {
	e.t.Helper()
	ps := e.open()
	if len(ps) != 1 || ps[0].Node != node {
		var got []string
		for _, p := range ps {
			got = append(got, p.Node+": "+p.Title)
		}
		e.t.Fatalf("open issues %v, want one on %s", got, node)
	}
	return ps[0]
}

func sorted(s []string) []string {
	out := append([]string(nil), s...)
	sort.Strings(out)
	return out
}

func texts(p engine.Issue, kind string) []string {
	var out []string
	for _, ev := range p.Events {
		if ev.Kind == kind {
			out = append(out, ev.Text)
		}
	}
	return out
}

func TestFoldHAHostDownFoldsItsServices(t *testing.T) {
	e := newFoldEnv(t)
	e.setDown("wren", "dns", "mqtt")
	e.advance(2*time.Minute + step)
	p := e.only("wren")
	if p.Root != "wren" || !reflect.DeepEqual(sorted(p.Children), []string{"dns", "mqtt"}) {
		t.Fatalf("root %q children %v", p.Root, p.Children)
	}
	if got := sorted(texts(p, engine.EvFolded)); !reflect.DeepEqual(got, []string{"folded in: dns unreachable", "folded in: mqtt unreachable"}) {
		t.Fatalf("fold events %v", got)
	}
	// Staying down adds nothing.
	e.advance(10 * time.Minute)
	if p := e.only("wren"); len(texts(p, engine.EvFolded)) != 2 {
		t.Fatalf("folded again: %v", texts(p, engine.EvFolded))
	}
}

func TestFoldHypervisorDownFoldsEveryVM(t *testing.T) {
	e := newFoldEnv(t)
	e.setDown("orion", "ci")
	e.setDown(vms...)
	e.advance(2*time.Minute + step)
	p := e.only("orion")
	// ci runs on pike, which runs on orion: it folds into the farthest
	// ancestor that is down, not into the VM.
	want := sorted(append(append([]string{}, vms...), "ci"))
	if !reflect.DeepEqual(sorted(p.Children), want) {
		t.Fatalf("children %v, want %v", sorted(p.Children), want)
	}
}

func TestFoldAtticSwitchDownFoldsWhatIsBehindIt(t *testing.T) {
	e := newFoldEnv(t)
	e.setDown("sw-attic", "ap-loft", "finch", "printing")
	// sw-attic has ancestors that stay up: it waits out the settle window.
	e.advance(2*time.Minute + settle + step)
	p := e.only("sw-attic")
	want := []string{"ap-loft", "finch", "printing"}
	if !reflect.DeepEqual(sorted(p.Children), want) {
		t.Fatalf("children %v, want %v", sorted(p.Children), want)
	}
}

func TestFoldUplinkDownFoldsTheNetworkBehindIt(t *testing.T) {
	e := newFoldEnv(t)
	down := []string{"gw", "sw-core", "sw-attic", "ap-garden", "ap-loft", "finch", "printing"}
	e.setDown("isp-fibre")
	e.setDown(down...)
	e.advance(2*time.Minute + step)
	p := e.only("isp-fibre")
	if !reflect.DeepEqual(sorted(p.Children), sorted(down)) {
		t.Fatalf("children %v, want %v", sorted(p.Children), sorted(down))
	}
}

func TestFoldChildFailsBeforeParent(t *testing.T) {
	e := newFoldEnv(t)
	e.setDown("dns")
	e.advance(100 * time.Second)
	e.setDown("wren")
	// The child's raise is due at 2 min and waits; the parent's opens at
	// 100 s + 2 min. Nothing may open on the child meanwhile.
	for i := 0; i < 16; i++ { // 4 min in steps
		e.advance(step)
		for _, p := range e.open() {
			if p.Node == "dns" {
				t.Fatalf("child opened its own issue at %s", e.now.Format(time.TimeOnly))
			}
		}
	}
	p := e.only("wren")
	if !reflect.DeepEqual(p.Children, []string{"dns"}) {
		t.Fatalf("children %v", p.Children)
	}
}

func TestFoldParentTurnsDownLateInTheWindow(t *testing.T) {
	e := newFoldEnv(t)
	e.setDown("dns")
	e.advance(2 * time.Minute) // raise due now: the settle window starts
	e.advance(165 * time.Second)
	e.setDown("wren") // 15 s before the window ends
	// The parent opens only 2 min later, past the window: the child waits
	// for it because the parent is going down.
	e.advance(time.Minute)
	if ps := e.open(); len(ps) != 0 {
		t.Fatalf("child opened although its parent is going down: %+v", ps)
	}
	e.advance(time.Minute + 2*step)
	p := e.only("wren")
	if !reflect.DeepEqual(p.Children, []string{"dns"}) {
		t.Fatalf("children %v", p.Children)
	}
}

func TestFoldParentNeverDownOpensAfterExactlyTheWindow(t *testing.T) {
	e := newFoldEnv(t)
	start := e.now
	e.setDown("dns")
	e.advance(2 * time.Minute)
	// Down since start+15 s (the first report), so the raise is due at
	// start+15 s+2 min. The settle window runs from there.
	due := start.Add(step + 2*time.Minute)
	e.advance(due.Add(settle).Sub(e.now) - step)
	// The last 15 s in 1 s steps: nothing until the full 180 s.
	e.advanceBy(step-time.Second, time.Second)
	if ps := e.open(); len(ps) != 0 {
		t.Fatalf("opened before the settle window ended, at due + %s: %+v", e.now.Sub(due), ps)
	}
	e.advanceBy(time.Second, time.Second)
	p := e.only("dns")
	if !p.Opened.Equal(due.Add(settle)) {
		t.Fatalf("opened at %s, want %s (due + 180 s)", p.Opened.Format(time.TimeOnly), due.Add(settle).Format(time.TimeOnly))
	}
	if len(p.Children) != 0 {
		t.Fatalf("children %v", p.Children)
	}
}

func TestFoldParentTurnsDownAndBackWithinTheWindow(t *testing.T) {
	e := newFoldEnv(t)
	e.setDown("dns")
	e.advance(2*time.Minute + step) // due
	e.setDown("wren")
	e.advance(time.Minute) // parent down, not yet for its 2 min
	e.setUp("wren")
	e.advance(2 * time.Minute)
	// The parent never opened; once it is back the child opens after its
	// window.
	p := e.only("dns")
	if len(texts(p, engine.EvRaised)) != 1 {
		t.Fatalf("events %+v", p.Events)
	}
}

func TestFoldParentRecoversChildStaysDown(t *testing.T) {
	e := newFoldEnv(t)
	e.setDown("wren", "dns")
	e.advance(2*time.Minute + step)
	root := e.only("wren")
	e.setUp("wren")
	e.advance(time.Minute + 2*step)
	child := e.only("dns")
	if raised := texts(child, engine.EvRaised); len(raised) != 1 ||
		!strings.Contains(raised[0], "Was folded into L") || !strings.Contains(raised[0], "wren recovered") {
		t.Fatalf("child events %+v", child.Events)
	}
	r, err := e.eng.Issue(root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r.State != engine.StateResolved {
		t.Fatalf("root state %s", r.State)
	}
	un := texts(r, engine.EvUnfolded)
	if len(un) != 1 || !strings.Contains(un[0], "dns still failing after wren recovered: own issue L") {
		t.Fatalf("root events %+v", r.Events)
	}
	if !reflect.DeepEqual(r.Children, []string{"dns"}) {
		t.Fatalf("root children %v: a folded child stays listed", r.Children)
	}
}

func TestFoldChildRecoversWhileParentDown(t *testing.T) {
	e := newFoldEnv(t)
	e.setDown("wren", "dns")
	e.advance(2*time.Minute + step)
	e.setUp("dns")
	e.advance(time.Minute + 2*step)
	p := e.only("wren")
	if un := texts(p, engine.EvUnfolded); len(un) != 1 || !strings.HasPrefix(un[0], "dns recovered") {
		t.Fatalf("events %+v", p.Events)
	}
	// The parent recovering later opens nothing for the child.
	e.setUp("wren")
	e.advance(5 * time.Minute)
	if ps := e.open(); len(ps) != 0 {
		t.Fatalf("open %+v", ps)
	}
}

func TestFoldDiskWarningOnParentDoesNotFold(t *testing.T) {
	e := newFoldEnv(t)
	e.diskRule()
	e.st.SetItemMeta("orion", "fs_usage/root", "test", state.Meta{Name: "disk /", Unit: "%", Kind: state.KindNumber})
	for i := 0; i < 24; i++ { // 6 min at 95 %
		e.feed("orion", "fs_usage/root", "95")
		e.advance(step)
	}
	if p := e.only("orion"); !strings.Contains(p.Title, "disk") {
		t.Fatalf("disk issue: %+v", p)
	}
	e.setDown("pike")
	for i := 0; i < 24; i++ { // 2 min raise, 3 min settle, margin
		e.feed("orion", "fs_usage/root", "95")
		e.advance(step)
	}
	ps := e.open()
	if len(ps) != 2 {
		t.Fatalf("open %+v", ps)
	}
	for _, p := range ps {
		if len(p.Children) != 0 {
			t.Fatalf("%s has children %v", p.Node, p.Children)
		}
	}
}

func TestFoldedStateSurvivesRestart(t *testing.T) {
	e := newFoldEnv(t)
	e.setDown("wren", "dns", "mqtt")
	e.advance(2*time.Minute + step)
	before := e.only("wren")

	e.restartFold()
	p := e.only("wren")
	if p.ID != before.ID || !reflect.DeepEqual(sorted(p.Children), []string{"dns", "mqtt"}) {
		t.Fatalf("after restart: id %d children %v", p.ID, p.Children)
	}
	// Still down after the restart: the services stay folded, nothing new
	// opens and nothing is folded twice.
	e.advance(10 * time.Minute)
	p = e.only("wren")
	if len(texts(p, engine.EvFolded)) != 2 {
		t.Fatalf("fold events after restart %v", texts(p, engine.EvFolded))
	}
	// The reloaded folds still end correctly: parent back, services down.
	e.setUp("wren")
	e.advance(time.Minute + 2*step)
	var nodes []string
	for _, q := range e.open() {
		nodes = append(nodes, q.Node)
	}
	if !reflect.DeepEqual(sorted(nodes), []string{"dns", "mqtt"}) {
		t.Fatalf("open after parent recovery %v", nodes)
	}
}

func TestNodeSummary(t *testing.T) {
	e := newFoldEnv(t)
	e.setDown("wren", "dns")
	e.advance(2*time.Minute + step)
	open, folded := e.eng.NodeSummary()
	root := e.only("wren")
	if open["wren"] != 1 || open["dns"] != 0 || folded["dns"] != root.ID {
		t.Fatalf("open %v folded %v", open, folded)
	}
}

func TestForgetFoldedChildEndsTheFold(t *testing.T) {
	e := newFoldEnv(t)
	e.setDown("wren", "dns")
	e.advance(2*time.Minute + step)
	if err := e.eng.ForgetNode("dns", e.db.DeleteNode); err != nil {
		t.Fatal(err)
	}
	e.m.NodeForgotten("dns")
	if _, folded := e.eng.NodeSummary(); len(folded) != 0 {
		t.Fatalf("folded after forget %v", folded)
	}
}
