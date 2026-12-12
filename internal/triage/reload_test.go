package triage

import (
	"errors"
	"sync"
	"testing"
	"time"
)

// New targets and a new minimum interval apply to the next request, with no
// new Service; a run that already started keeps the targets it began with.
func TestServiceSetTargets(t *testing.T) {
	a := &fakeTarget{name: "claudecode", text: "from a"}
	b := &fakeTarget{name: "claudeapi", text: "from b"}
	s, fe, clock := newService(t, a)
	ask(t, s, "first")
	s.Wait()
	if a.calls() != 1 || b.calls() != 0 {
		t.Fatalf("calls %d %d", a.calls(), b.calls())
	}
	s.SetTargets([]TargetSpec{{Target: b, Timeout: time.Minute}}, 0)
	if got := s.TargetNames(); len(got) != 1 || got[0] != "claudeapi" {
		t.Fatalf("names %v", got)
	}
	clock.Advance(time.Second)
	ask(t, s, "second")
	s.Wait()
	if a.calls() != 1 || b.calls() != 1 {
		t.Fatalf("after the change: calls %d %d", a.calls(), b.calls())
	}
	if fe.last().Text != "from b" {
		t.Errorf("note %q", fe.last().Text)
	}
	if st := s.State(); st.MinInterval != "0s" || len(st.Targets) != 1 {
		t.Errorf("state %+v", st)
	}
	// No targets: requests are refused as before.
	s.SetTargets(nil, 0)
	if err := s.Ask(7, "third", "me"); !errors.Is(err, ErrNoTargets) {
		t.Errorf("ask with no targets: %v", err)
	}
}

func TestServiceSetTargetsWhileRunning(t *testing.T) {
	a := &fakeTarget{name: "claudecode", text: "x"}
	s, _, clock := newService(t, a)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			s.SetTargets([]TargetSpec{{Target: a, Timeout: time.Minute}}, time.Duration(i)*time.Millisecond)
			s.Builder.SetMaxBytes(20000 + i)
		}
	}()
	for i := 0; i < 20; i++ {
		clock.Advance(time.Hour)
		ask(t, s, "q")
		_ = s.TargetNames()
		_ = s.TargetStates()
		s.Wait()
	}
	wg.Wait()
}

// The bundle limit changes for the next bundle.
func TestBuilderSetMaxBytes(t *testing.T) {
	b, _, _ := fixture(t)
	b.SetMaxBytes(12000)
	bd, err := b.Build(7, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(bd.Text) > 12000 {
		t.Fatalf("bundle %d bytes over the new cap", len(bd.Text))
	}
	b.SetMaxBytes(0) // refused: the limit in force stays
	if b.Limit() != 12000 {
		t.Errorf("limit %d", b.Limit())
	}
}
