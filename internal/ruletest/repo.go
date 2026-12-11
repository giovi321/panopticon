package ruletest

import (
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

// memRepo is the engine's store for a test run: in memory, thrown away
// after the run, so a test never writes an issue, an event or a delivery.
type memRepo struct {
	mu     sync.Mutex
	rules  []engine.Rule
	issues []engine.Issue
	nextID int64
}

func (m *memRepo) ListRules() ([]engine.Rule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]engine.Rule(nil), m.rules...), nil
}

func (m *memRepo) InsertRule(r engine.Rule) (engine.Rule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rules = append(m.rules, r)
	return r, nil
}

func (m *memRepo) UpdateRule(engine.Rule) error { return nil }
func (m *memRepo) DeleteRule(int64) error       { return nil }

// SeedRules seeds nothing: the run evaluates only the rule under test.
func (m *memRepo) SeedRules([]engine.Rule) error { return nil }

func (m *memRepo) ActiveIssues() ([]engine.Issue, error) { return nil, nil }

func (m *memRepo) Issues(all bool) ([]engine.Issue, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]engine.Issue, len(m.issues))
	copy(out, m.issues)
	return out, nil
}

func (m *memRepo) Issue(id int64) (engine.Issue, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.issues {
		if p.ID == id {
			return p, true, nil
		}
	}
	return engine.Issue{}, false, nil
}

// IssueIDsByNumber: a test run keeps no vault notes.
func (m *memRepo) IssueIDsByNumber(int) ([]int64, error) { return nil, nil }

func (m *memRepo) InsertIssue(p engine.Issue, ev engine.Event) (engine.Issue, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	p.ID = m.nextID
	p.Ref, p.Local = engine.LocalRef(p.ID), engine.LocalRef(p.ID)
	p.Events = []engine.Event{ev}
	m.issues = append(m.issues, p)
	return p, nil
}

func (m *memRepo) UpdateIssue(p engine.Issue) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.issues {
		if m.issues[i].ID == p.ID {
			ev := m.issues[i].Events
			m.issues[i] = p
			m.issues[i].Events = ev
		}
	}
	return nil
}

func (m *memRepo) AddEvent(id int64, e engine.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.issues {
		if m.issues[i].ID == id {
			m.issues[i].Events = append(m.issues[i].Events, e)
		}
	}
	return nil
}

func (m *memRepo) InsertFold(f engine.Fold) (engine.Fold, error) { return f, nil }
func (m *memRepo) EndFold(int64, time.Time) error                { return nil }
func (m *memRepo) ActiveFolds() ([]engine.Fold, error)           { return nil, nil }
