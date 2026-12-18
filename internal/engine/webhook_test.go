package engine_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
)

const whKey = "webhook/plaud-sync/failing"

// post publishes the failing flag of a script with a message, the way the
// webhook sink does: attributes first on the item, then the evaluation.
func (e *env) post(v, msg string) {
	e.t.Helper()
	e.st.EnsureNode("gc", "host", "test")
	e.st.SetNodeInfo("gc", "GC01servicesSRVR", "", "test")
	e.st.SetItemMeta("gc", whKey, "webhook", state.Meta{Name: "plaud-sync failing", Kind: state.KindBool})
	raw := "false"
	if v == "1" {
		raw = "true"
	}
	e.st.Observe(state.Observation{Node: "gc", Key: whKey, Source: "webhook", Raw: raw, Kind: state.KindBool, At: e.now})
	attrs := []byte(nil)
	if msg != "" {
		attrs, _ = json.Marshal(map[string]string{"message": msg})
	}
	e.st.SetItemAttributes("gc", whKey, "webhook", attrs)
	e.eng.Evaluate()
}

func (e *env) events(id int64) []engine.Event {
	e.t.Helper()
	p, ok, err := e.db.Issue(id)
	if err != nil || !ok {
		e.t.Fatalf("issue %d: %v %v", id, ok, err)
	}
	return p.Events
}

func countKind(evs []engine.Event, kind string) int {
	n := 0
	for _, ev := range evs {
		if ev.Kind == kind {
			n++
		}
	}
	return n
}

func reportedTexts(evs []engine.Event) []string {
	var out []string
	for _, ev := range evs {
		if ev.Kind == engine.EvReported {
			out = append(out, ev.Text)
		}
	}
	return out
}

func TestWebhookTitleUsesMessage(t *testing.T) {
	e := newEnv(t)
	e.post("1", "auth: HTTP 401")
	ps := e.issues(false)
	var got *engine.Issue
	for i := range ps {
		if ps[i].ItemKey == whKey {
			got = &ps[i]
		}
	}
	if got == nil {
		t.Fatalf("no webhook issue: %+v", ps)
	}
	if want := "GC01servicesSRVR plaud-sync failing: auth: HTTP 401"; got.Title != want {
		t.Fatalf("title %q want %q", got.Title, want)
	}
	if !strings.HasSuffix(got.Events[0].Text, " - auth: HTTP 401") || got.Events[0].Kind != engine.EvRaised {
		t.Fatalf("raised event %+v", got.Events[0])
	}
}

func TestNonWebhookItemKeepsItsTitle(t *testing.T) {
	e := newEnv(t)
	e.st.EnsureNode("gc", "host", "test")
	e.st.SetNodeInfo("gc", "GC01servicesSRVR", "", "test")
	e.st.SetItemMeta("gc", "docker/x/failing", "test", state.Meta{Name: "x failing", Kind: state.KindBool})
	e.rule(engine.Rule{Name: "dockerx", Selector: engine.Selector{Key: "docker/*/failing"},
		Raise: "[VALUE] == 1", Clear: "[VALUE] == 0", Severity: engine.SevWarning})
	e.st.Observe(state.Observation{Node: "gc", Key: "docker/x/failing", Source: "test", Raw: "true", Kind: state.KindBool, At: e.now})
	e.st.SetItemAttributes("gc", "docker/x/failing", "test", []byte(`{"message":"boom"}`))
	e.eng.Evaluate()
	var title string
	for _, p := range e.issues(false) {
		if p.ItemKey == "docker/x/failing" {
			title = p.Title
		}
	}
	if title != "GC01servicesSRVR x failing" {
		t.Fatalf("title %q", title)
	}
}

func TestRepeatAddsReportedOncePer10Minutes(t *testing.T) {
	e := newEnv(t)
	e.post("1", "a")
	id := e.webhookIssue()
	e.now = e.now.Add(time.Minute)
	e.post("1", "b")
	if n := countKind(e.events(id), engine.EvReported); n != 0 {
		t.Fatalf("reported after 1m: %d", n)
	}
	e.now = e.now.Add(10 * time.Minute) // +11m, the same "b" posted again
	e.post("1", "b")
	if got := reportedTexts(e.events(id)); len(got) != 1 || got[0] != "b" {
		t.Fatalf("reported at 11m: %v", got)
	}
	e.now = e.now.Add(time.Minute) // +12m
	e.post("1", "c")
	if got := reportedTexts(e.events(id)); len(got) != 1 {
		t.Fatalf("reported at 12m: %v", got)
	}
	e.now = e.now.Add(9 * time.Minute) // +21m, Evaluate only
	e.eng.Evaluate()
	if got := reportedTexts(e.events(id)); len(got) != 2 || got[1] != "c" {
		t.Fatalf("reported at 21m: %v", got)
	}
}

func (e *env) webhookIssue() int64 {
	e.t.Helper()
	for _, p := range e.issues(false) {
		if p.ItemKey == whKey {
			return p.ID
		}
	}
	e.t.Fatal("no webhook issue")
	return 0
}

func TestSameMessageAddsNoReported(t *testing.T) {
	e := newEnv(t)
	e.post("1", "a")
	id := e.webhookIssue()
	for i := 0; i < 5; i++ {
		e.now = e.now.Add(15 * time.Minute)
		e.post("1", "a")
	}
	if n := countKind(e.events(id), engine.EvReported); n != 0 {
		t.Fatalf("reported %d", n)
	}
}

func TestRestartDoesNotRepeatLastMessage(t *testing.T) {
	e := newEnv(t)
	e.post("1", "a")
	id := e.webhookIssue()
	e.restart()
	e.now = e.now.Add(30 * time.Minute)
	e.post("1", "a")
	if n := countKind(e.events(id), engine.EvReported); n != 0 {
		t.Fatalf("reported after restart: %d", n)
	}
	// A changed message after the restart is reported.
	e.now = e.now.Add(time.Minute)
	e.post("1", "b")
	if got := reportedTexts(e.events(id)); len(got) != 1 || got[0] != "b" {
		t.Fatalf("reported %v", got)
	}
	// And a restart after a reported event compares against that text.
	e.restart()
	e.now = e.now.Add(30 * time.Minute)
	e.post("1", "b")
	if got := reportedTexts(e.events(id)); len(got) != 1 {
		t.Fatalf("reported after second restart %v", got)
	}
}

func TestRestartRaisedTextWithDashInRule(t *testing.T) {
	// The raised text carries " - " inside the rule's own text; the
	// comparison must not parse it.
	e := newEnv(t)
	e.clearRules()
	e.rule(engine.Rule{Name: "dash", Selector: engine.Selector{Key: "webhook/*/failing"},
		Raise: "[VALUE] == 1", Clear: "[VALUE] == 0", Severity: engine.SevWarning})
	e.post("1", "x - y")
	id := e.webhookIssue()
	e.restart()
	e.now = e.now.Add(30 * time.Minute)
	e.post("1", "x - y")
	if n := countKind(e.events(id), engine.EvReported); n != 0 {
		t.Fatalf("reported %d", n)
	}
}

func TestEmptyMessageNeverReports(t *testing.T) {
	e := newEnv(t)
	e.post("1", "a")
	id := e.webhookIssue()
	e.now = e.now.Add(15 * time.Minute)
	e.post("1", "")
	e.now = e.now.Add(15 * time.Minute)
	e.post("1", "a") // lastMessage kept: still the same text
	if n := countKind(e.events(id), engine.EvReported); n != 0 {
		t.Fatalf("reported %d", n)
	}
}

func TestPendingDroppedWhenIssueClears(t *testing.T) {
	e := newEnv(t)
	e.post("1", "a")
	id := e.webhookIssue()
	e.now = e.now.Add(time.Minute)
	e.post("1", "b") // pending
	e.now = e.now.Add(time.Minute)
	e.post("0", "all good")
	e.now = e.now.Add(15 * time.Minute)
	e.eng.Evaluate()
	evs := e.events(id)
	if n := countKind(evs, engine.EvReported); n != 0 {
		t.Fatalf("reported %d", n)
	}
	if countKind(evs, engine.EvRecovered) != 1 {
		t.Fatalf("events %+v", evs)
	}
}

func TestRecoveredCarriesOkMessage(t *testing.T) {
	e := newEnv(t)
	e.post("1", "a")
	id := e.webhookIssue()
	e.now = e.now.Add(time.Minute)
	e.post("0", "recovered after 3 runs")
	evs := e.events(id)
	last := evs[len(evs)-1]
	if last.Kind != engine.EvRecovered || !strings.HasSuffix(last.Text, " - recovered after 3 runs") {
		t.Fatalf("last event %+v", last)
	}
}

func TestWebhookRulesSeededOnce(t *testing.T) {
	e := newEnv(t)
	count := func() (n int, ids []int64) {
		rs, _ := e.eng.Rules()
		for _, r := range rs {
			if r.Name == "Script reports failure" || r.Name == "Script silent" {
				n++
				ids = append(ids, r.ID)
			}
		}
		return
	}
	if err := e.eng.Load(); err != nil {
		t.Fatal(err)
	}
	n, ids := count()
	if n != 2 {
		t.Fatalf("rules %d", n)
	}
	rs, _ := e.eng.Rules()
	for _, r := range rs {
		switch r.Name {
		case "Script reports failure":
			if !r.Enabled || r.Selector.Key != "webhook/*/failing" || r.Severity != engine.SevWarning || r.StaleAfter != "87600h" {
				t.Fatalf("rule %+v", r)
			}
		case "Script silent":
			if r.Enabled || r.Selector.Key != "webhook/*/silent" {
				t.Fatalf("rule %+v", r)
			}
		}
	}
	if err := e.eng.DeleteRule(ids[0]); err != nil {
		t.Fatal(err)
	}
	if err := e.eng.Load(); err != nil {
		t.Fatal(err)
	}
	if n, _ := count(); n != 1 {
		t.Fatalf("after delete and Load: %d", n)
	}
}

// staleAfter passes without a post: the item is stale, so only the flush at
// the end of the pass can write a pending message.
func TestPendingFlushedByEvaluateAlone(t *testing.T) {
	e := newEnv(t)
	// A rule without its own stale time: the seeded one never goes stale.
	e.clearRules()
	e.rule(engine.Rule{Name: "plain", Selector: engine.Selector{Key: "webhook/*/failing"},
		Raise: "[VALUE] == 1", Clear: "[VALUE] == 0", Severity: engine.SevWarning})
	e.post("1", "a")
	id := e.webhookIssue()
	e.now = e.now.Add(time.Minute)
	e.post("1", "b") // pending, 1m after the raise
	e.now = e.now.Add(10 * time.Minute)
	e.eng.Evaluate() // the item is stale: step adds nothing
	if got := reportedTexts(e.events(id)); len(got) != 1 || got[0] != "b" {
		t.Fatalf("reported %v", got)
	}
}

func TestPendingNotFlushedWhileClearHolds(t *testing.T) {
	e := newEnv(t)
	e.clearRules()
	e.rule(engine.Rule{Name: "slow", Selector: engine.Selector{Key: "webhook/*/failing"},
		Raise: "[VALUE] == 1", Clear: "[VALUE] == 0", ClearFor: "30m", Severity: engine.SevWarning})
	e.post("1", "a")
	id := e.webhookIssue()
	e.now = e.now.Add(time.Minute)
	e.post("1", "b") // pending
	e.now = e.now.Add(time.Minute)
	e.post("0", "ok") // the clear condition holds, the delay has not run out
	e.now = e.now.Add(9 * time.Minute)
	e.eng.Evaluate() // stale item, 11m after the raise
	if n := countKind(e.events(id), engine.EvReported); n != 0 {
		t.Fatalf("reported %d while the item reports ok", n)
	}
}

// A clearing value whose attributes are an empty object carries no message:
// the recovered text must not repeat the failure's.
func TestRecoveredWithEmptyAttributesHasNoOldMessage(t *testing.T) {
	e := newEnv(t)
	e.post("1", "a")
	id := e.webhookIssue()
	e.now = e.now.Add(time.Minute)
	e.st.Observe(state.Observation{Node: "gc", Key: whKey, Source: "webhook", Raw: "false", Kind: state.KindBool, At: e.now})
	e.st.SetItemAttributes("gc", whKey, "webhook", []byte(`{}`))
	e.eng.Evaluate()
	evs := e.events(id)
	last := evs[len(evs)-1]
	if last.Kind != engine.EvRecovered || strings.HasSuffix(last.Text, " - a") {
		t.Fatalf("last event %+v", last)
	}
}

// A script posts only when its state changes, so a failure post stays the
// current value however long it is quiet: the seeded rule raises on it even
// when the first evaluation comes after the global stale time (a restart, a
// slow pass), and an ok post still clears the issue.
func TestWebhookFailureStaysCurrentPastStaleTime(t *testing.T) {
	e := newEnv(t)
	e.st.EnsureNode("gc", "host", "test")
	e.st.SetNodeInfo("gc", "GC01servicesSRVR", "", "test")
	e.st.SetItemMeta("gc", whKey, "webhook", state.Meta{Name: "plaud-sync failing", Kind: state.KindBool})
	e.st.Observe(state.Observation{Node: "gc", Key: whKey, Source: "webhook", Raw: "true", Kind: state.KindBool, At: e.now})
	e.now = e.now.Add(3 * stale)
	e.eng.Evaluate()
	id := e.webhookIssue()
	e.now = e.now.Add(time.Minute)
	e.post("0", "ok")
	for _, p := range e.issues(false) {
		if p.ID == id {
			t.Fatalf("issue still open after an ok post: %+v", p)
		}
	}
}
