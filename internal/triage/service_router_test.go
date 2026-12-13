package triage

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/engine"
)

// newRoutedService is newService with the targets behind the router, as in
// the running process. caps maps a target name to its daily cap.
func newRoutedService(t *testing.T, caps map[string]float64, targets ...*fakeTarget) (*Service, *fakeEngine, *ai.Router) {
	s, fe, clock := newService(t)
	r := ai.NewRouter(fe)
	r.Now = clock.Now
	var rt ai.Routing
	rt.Tasks = map[string][]string{}
	for _, ft := range targets {
		rt.Targets = append(rt.Targets, ai.Entry{Target: AsAITarget(ft.name, ai.TypeWebhook, ft),
			Cfg: ai.TargetConfig{ID: ft.name, Type: ai.TypeWebhook, Enabled: true, Timeout: 5 * time.Minute, DailyCapUSD: caps[ft.name]}})
		rt.Tasks[ai.TaskTriage] = append(rt.Tasks[ai.TaskTriage], ft.name)
	}
	r.Set(rt)
	s.Router = r
	return s, fe, r
}

func TestRoutedFallbackOrder(t *testing.T) {
	a := &fakeTarget{name: "claudecode", err: errors.New("gate status usage-limit: limit reached")}
	b := &fakeTarget{name: "claudeapi", text: "known #212", cost: 0.4}
	s, fe, r := newRoutedService(t, nil, a, b)
	ask(t, s, "is this #212?")
	s.Wait()
	want := "triage_requested/me triage_started/core agent_note/claudeapi"
	if got := strings.Join(fe.kinds(), " "); got != want {
		t.Fatalf("events %s, want %s", got, want)
	}
	if b.reqs[0].Question != "is this #212?" || b.reqs[0].Bundle == nil || a.reqs[0].Session != b.reqs[0].Session {
		t.Errorf("requests %+v %+v", a.reqs, b.reqs)
	}
	if !strings.Contains(fe.events[1].Text, "Sent to triage: claudecode, then claudeapi. Question: is this #212?") {
		t.Errorf("start text %q", fe.events[1].Text)
	}
	if spent, _, _ := fe.SpendDay("2026-12-07", "claudeapi"); spent != 0.4 {
		t.Errorf("spend %f", spent)
	}
	states := s.TargetStates()
	if len(states) != 2 || states[0].State != "unavailable" || states[1].State != "ok" {
		t.Errorf("states %+v", states)
	}
	if got := r.TaskTargets(ai.TaskTriage); len(got) != 2 {
		t.Errorf("task targets %v", got)
	}
}

func TestRoutedAllTargetsFail(t *testing.T) {
	a := &fakeTarget{name: "claudecode", err: errors.New("ssh: connection refused")}
	b := &fakeTarget{name: "claudeapi", err: errors.New("claude api: status 529")}
	s, fe, _ := newRoutedService(t, nil, a, b)
	ask(t, s, "")
	s.Wait()
	last := fe.last()
	if last.Kind != engine.EvTriageFailed || !strings.Contains(last.Text, "claudecode: ssh: connection refused; claudeapi: claude api: status 529") {
		t.Fatalf("last %+v", last)
	}
}

func TestRoutedDailyCapAndDeferred(t *testing.T) {
	a := &fakeTarget{name: "claudecode", text: "a"}
	b := &fakeTarget{name: "claudeapi", text: "b"}
	s, fe, _ := newRoutedService(t, map[string]float64{"claudecode": 1}, a, b)
	fe.AddSpend("2026-12-07", "claudecode", "smart-review", 1.2, 0, 0)
	ask(t, s, "")
	s.Wait()
	if a.calls() != 0 || b.calls() != 1 || fe.last().Who != "claudeapi" {
		t.Fatalf("calls %d %d, last %+v", a.calls(), b.calls(), fe.last())
	}

	w := &fakeTarget{name: "webhook", err: ErrDeferred}
	s, fe, _ = newRoutedService(t, nil, w)
	ask(t, s, "")
	s.Wait()
	if p, _ := fe.Issue(7); p.Triage != engine.TriageThinking {
		t.Errorf("deferred: %s (%v)", p.Triage, fe.kinds())
	}
}

func TestRoutedNoTargets(t *testing.T) {
	s, _, _ := newRoutedService(t, nil)
	if err := s.Ask(7, "", "me"); !errors.Is(err, ErrNoTargets) {
		t.Errorf("no targets: %v", err)
	}
}
