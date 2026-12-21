package gate

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

var t0 = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

// fakeReader is an in-memory Reader.
type fakeReader struct {
	issues   map[int64]engine.Issue
	events   map[int64][]channels.Event
	rules    map[int64]engine.Rule
	states   map[int64][2]channels.GateDecision
	byRule   map[int64][]channels.GateDecision
	examples []channels.GateExample
	attrs    map[string]json.RawMessage
	parents  map[string][]string
}

func newReader() *fakeReader {
	return &fakeReader{issues: map[int64]engine.Issue{}, events: map[int64][]channels.Event{}, rules: map[int64]engine.Rule{},
		states: map[int64][2]channels.GateDecision{}, byRule: map[int64][]channels.GateDecision{}, attrs: map[string]json.RawMessage{},
		parents: map[string][]string{}}
}

func (r *fakeReader) addIssue(id int64, rule int64, node, title, state string) engine.Issue {
	p := engine.Issue{ID: id, RuleID: rule, Node: node, ItemKey: "smart_verdict", Title: title, State: state, Severity: "warning",
		Fingerprint: fmt.Sprintf("fp-%d", id), Opened: t0.Add(-time.Hour), Local: engine.LocalRef(id), Ref: engine.LocalRef(id)}
	r.issues[id] = p
	return p
}

func (r *fakeReader) addEvent(id, issue int64, kind, text string) {
	r.events[issue] = append(r.events[issue], channels.Event{ID: id, IssueID: issue, Event: engine.Event{At: t0, Kind: kind, Who: "core", Text: text}})
}

func (r *fakeReader) Issue(id int64) (engine.Issue, bool, error) {
	p, ok := r.issues[id]
	return p, ok, nil
}
func (r *fakeReader) Event(id int64) (channels.Event, bool, error) {
	for _, evs := range r.events {
		for _, e := range evs {
			if e.ID == id {
				return e, true, nil
			}
		}
	}
	return channels.Event{}, false, nil
}
func (r *fakeReader) EventsOf(issue, upTo int64) ([]channels.Event, error) {
	var out []channels.Event
	for _, e := range r.events[issue] {
		if e.ID <= upTo {
			out = append(out, e)
		}
	}
	return out, nil
}
func (r *fakeReader) Rule(id int64) (engine.Rule, bool, error) {
	ru, ok := r.rules[id]
	return ru, ok, nil
}
func (r *fakeReader) IssuesByFingerprint(fp string, since time.Time, exclude int64) ([]engine.Issue, error) {
	var out []engine.Issue
	for _, p := range r.issues {
		if p.Fingerprint == fp && p.ID != exclude && !p.Opened.Before(since) {
			out = append(out, p)
		}
	}
	return out, nil
}
func (r *fakeReader) IssuesOfRuleSince(rule int64, since time.Time) ([]engine.Issue, error) {
	var out []engine.Issue
	for id := int64(1); id < 1000; id++ {
		if p, ok := r.issues[id]; ok && p.RuleID == rule && (p.State == engine.StateOpen || !p.Opened.Before(since)) {
			out = append(out, p)
		}
	}
	return out, nil
}
func (r *fakeReader) OpenIssuesOnNode(node string) ([]engine.Issue, error) {
	var out []engine.Issue
	for id := int64(1); id < 1000; id++ {
		if p, ok := r.issues[id]; ok && p.Node == node && p.State == engine.StateOpen {
			out = append(out, p)
		}
	}
	return out, nil
}
func (r *fakeReader) Parents(node string) []string { return r.parents[node] }
func (r *fakeReader) ItemAttributes(node, key string) (string, json.RawMessage, bool) {
	a, ok := r.attrs[node+"/"+key]
	return "-1", a, ok
}
func (r *fakeReader) IssueGateState(issue int64) (channels.GateDecision, channels.GateDecision, bool, error) {
	s, ok := r.states[issue]
	return s[0], s[1], ok, nil
}
func (r *fakeReader) GateDecisions(f channels.GateFilter) ([]channels.GateDecision, error) {
	return r.byRule[f.RuleID], nil
}
func (r *fakeReader) GateFeedbackExamples(rule int64, n int) ([]channels.GateExample, error) {
	if n > len(r.examples) {
		n = len(r.examples)
	}
	return r.examples[:n], nil
}

func hold(id, issue int64, reason string) channels.GateDecision {
	return channels.GateDecision{ID: id, NewGateDecision: channels.NewGateDecision{IssueID: issue, Decision: channels.GateHold, Reason: reason,
		Source: channels.GateSourceAI}, Applied: true, Created: t0.Add(-30 * time.Minute)}
}

func pend(event, issue, rule int64, node string) Pending {
	return Pending{EventID: event, IssueID: issue, RuleID: rule, Kind: engine.EvRaised, Node: node, Severity: "warning",
		Channels: []string{"tg"}, DeliveryIDs: []int64{event * 10}, Created: t0, GateUntil: t0.Add(150 * time.Second)}
}

func testConfig() Config {
	return Config{Enabled: true, Timeout: 150 * time.Second, RunnerDeadline: 90 * time.Second, BatchWindow: 30 * time.Second,
		AvailTimeout: 60 * time.Second, MaxRunsPerDay: 300, FeedbackExamples: 20, Model: "sonnet", MaxBundleBytes: 16000}
}

// siblings builds the plan's burst: n open issues of rule 1 on three nodes,
// issue 100 being the one with the pending event 1000.
func siblings(n int) (*fakeReader, []Pending) {
	r := newReader()
	r.rules[1] = engine.Rule{ID: 1, Name: "SMART review failed", Type: engine.TypeThreshold, Severity: "warning", Raise: "value < 0", Track: "lasting", Gate: engine.GateAI}
	nodes := []string{"node-a", "node-b", "node-c"}
	for i := 0; i < n; i++ {
		id := int64(100 + i)
		r.addIssue(id, 1, nodes[i%3], fmt.Sprintf("disk-%04d review failed", i), engine.StateOpen)
		r.addEvent(1000+id, id, engine.EvRaised, "review failed")
	}
	return r, []Pending{pend(1100, 100, 1, "node-a")}
}

func TestBundleListsSiblingIssues(t *testing.T) {
	r, batch := siblings(8)
	r.states[103] = [2]channels.GateDecision{hold(5, 103, "tooling failure"), hold(5, 103, "tooling failure")}
	out, ids, err := Build(r, batch, testConfig(), t0)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != 1100 {
		t.Fatalf("ids %v", ids)
	}
	for i := 1; i < 8; i++ {
		if !strings.Contains(out, fmt.Sprintf("L%d ", 100+i)) {
			t.Errorf("sibling L%d missing:\n%s", 100+i, out)
		}
	}
	for _, n := range []string{"node-a", "node-b", "node-c"} {
		if !strings.Contains(out, n) {
			t.Errorf("node %s missing", n)
		}
	}
	if !strings.Contains(out, "hold: tooling failure") {
		t.Errorf("sibling decision missing:\n%s", out)
	}
	if !strings.Contains(out, "Event 1100") {
		t.Errorf("event id missing")
	}
}

func TestBundleCarriesItemAttributes(t *testing.T) {
	r, batch := siblings(2)
	r.attrs["node-a/smart_verdict"] = json.RawMessage(`{"verdict":"failed","summary":"The reply could not be read: bad session"}`)
	out, _, err := Build(r, batch, testConfig(), t0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "The reply could not be read: bad session") {
		t.Errorf("item attributes missing:\n%s", out)
	}
}

func TestBundleStripsSecrets(t *testing.T) {
	r, batch := siblings(2)
	r.addEvent(1101, 100, engine.EvComment, "password: hunter2hunter2")
	r.addEvent(1102, 100, engine.EvRaised, "call https://user:pw12345@host.example/x now")
	r.attrs["node-a/smart_verdict"] = json.RawMessage(`{"api_key":"sk-ant-abcdefghijklmnop","summary":"ok"}`)
	batch[0].EventID = 1102
	out, _, err := Build(r, batch, testConfig(), t0)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"hunter2", "pw12345", "sk-ant-abcdefgh"} {
		if strings.Contains(out, leak) {
			t.Errorf("bundle leaks %q:\n%s", leak, out)
		}
	}
}

func TestBundleCutToLimitKeepsEvents(t *testing.T) {
	r, _ := siblings(40)
	long := strings.Repeat("review output line with detail ", 6)
	for i := 0; i < 40; i++ {
		id := int64(100 + i)
		p := r.issues[id]
		p.Title = fmt.Sprintf("disk-%04d review failed on node: %s", i, long)
		r.issues[id] = p
		for k := 0; k < 15; k++ {
			r.addEvent((id-100)*20+int64(k)+1, id, engine.EvComment, long)
		}
	}
	for i := 0; i < 30; i++ {
		r.examples = append(r.examples, channels.GateExample{
			Decision: hold(int64(i+1), 100, long), Feedback: channels.GateFeedback{Verdict: channels.VerdictOKHold, Origin: channels.FeedbackOwner}})
	}
	batch := []Pending{pend(1100, 100, 1, "node-a"), pend(1101, 101, 1, "node-b"), pend(1102, 102, 1, "node-c")}
	cfg := testConfig()
	out, ids, err := Build(r, batch, cfg, t0)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > cfg.MaxBundleBytes {
		t.Errorf("bundle is %d bytes, limit %d", len(out), cfg.MaxBundleBytes)
	}
	if len(ids) != 3 {
		t.Errorf("ids %v", ids)
	}
	for _, id := range ids {
		if !strings.Contains(out, fmt.Sprintf("Event %d", id)) {
			t.Errorf("event %d cut", id)
		}
	}
	if !strings.Contains(out, "... and ") || !strings.Contains(out, " more") {
		t.Errorf("no '... and N more' line:\n%s", out)
	}
}

func TestBundlePreviouslyHeld(t *testing.T) {
	r, batch := siblings(2)
	r.states[100] = [2]channels.GateDecision{hold(7, 100, "runner failure, not disk health"), hold(7, 100, "runner failure, not disk health")}
	batch[0].Kind = engine.EvWorse
	out, _, err := Build(r, batch, testConfig(), t0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "previously held: runner failure, not disk health") {
		t.Errorf("previously held line missing:\n%s", out)
	}
}

func TestBundleOwnerInstructionsStayOutOfBundle(t *testing.T) {
	r, batch := siblings(2)
	cfg := testConfig()
	cfg.Instructions = "UPS on battery always pages"
	out, _, err := Build(r, batch, cfg, t0)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "UPS on battery") {
		t.Errorf("owner instructions are in the bundle")
	}
	if !strings.Contains(Instructions(cfg.Instructions), "UPS on battery always pages") {
		t.Errorf("owner instructions missing from the instructions")
	}
}

func TestBundleCutOrder(t *testing.T) {
	// Examples go first, then the issues' older events, then related issues.
	r, _ := siblings(40)
	long := strings.Repeat("review output line with detail ", 6)
	for i := 0; i < 40; i++ {
		id := int64(100 + i)
		for k := 0; k < 15; k++ {
			r.addEvent((id-100)*20+int64(k)+1, id, engine.EvComment, long)
		}
	}
	for i := 0; i < 20; i++ {
		r.examples = append(r.examples, channels.GateExample{Decision: hold(int64(i+1), 100, long),
			Feedback: channels.GateFeedback{ID: int64(i + 1), Verdict: channels.VerdictOKHold, Origin: channels.FeedbackOwner}})
	}
	batch := []Pending{pend(1100, 100, 1, "node-a")}
	for _, limit := range []int{16000, 9000, 6000, 4500, 4000} {
		cfg := testConfig()
		cfg.MaxBundleBytes = limit
		out, _, err := Build(r, batch, cfg, t0)
		if err != nil {
			t.Fatal(err)
		}
		examplesShown := strings.Count(out, "the gate chose hold")
		historyShown := strings.Contains(out, "last events of the issue")
		historyCut := strings.Contains(out, " older\n") || !historyShown
		relatedCut := false
		if i := strings.Index(out, "## Related issues"); i >= 0 {
			rel := out[i:]
			for _, next := range []string{"\n## Recent", "\n## Past"} {
				if j := strings.Index(rel, next); j >= 0 {
					rel = rel[:j]
				}
			}
			relatedCut = strings.Contains(rel, "- ... and ")
		}
		if historyCut && examplesShown > 0 {
			t.Errorf("limit %d: history was cut while %d examples remain", limit, examplesShown)
		}
		if relatedCut && historyShown {
			t.Errorf("limit %d: related issues were cut while history remains", limit)
		}
	}
}
