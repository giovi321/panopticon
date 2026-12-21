package gate

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/topo"
)

// Store is what the gate reads and writes in the database: the gate's own
// tables and the issue reads of the bundle. *store.Store implements it.
type Store interface {
	channels.GateStore
	Issue(id int64) (engine.Issue, bool, error)
	Event(id int64) (channels.Event, bool, error)
	EventsOf(issueID, upTo int64) ([]channels.Event, error)
	EventsTail(issueID int64, n int) ([]channels.Event, error)
	ListRules() ([]engine.Rule, error)
	// CountGateRun adds one AI request to the day's run count for a caller
	// that stores no decision carrying a run id.
	CountGateRun(day string) error
	IssuesByFingerprint(fingerprint string, since time.Time, exclude int64) ([]engine.Issue, error)
	IssuesOfRuleSince(ruleID int64, since time.Time) ([]engine.Issue, error)
	OpenIssuesOnNode(node string) ([]engine.Issue, error)
}

// Source is the Reader over a Store, the map and the state's items. Links
// and Item are optional: without them the bundle has no parent nodes and no
// item attributes.
type Source struct {
	Store Store
	Links func() []topo.Link
	Item  func(node, key string) (state.Item, bool)

	once  sync.Once
	rules map[int64]engine.Rule
	err   error
}

func (s *Source) Issue(id int64) (engine.Issue, bool, error)    { return s.Store.Issue(id) }
func (s *Source) Event(id int64) (channels.Event, bool, error)  { return s.Store.Event(id) }
func (s *Source) EventsOf(i, u int64) ([]channels.Event, error) { return s.Store.EventsOf(i, u) }
func (s *Source) EventsTail(i int64, n int) ([]channels.Event, error) {
	return s.Store.EventsTail(i, n)
}
func (s *Source) OpenIssuesOnNode(n string) ([]engine.Issue, error) {
	return s.Store.OpenIssuesOnNode(n)
}
func (s *Source) IssuesByFingerprint(fp string, since time.Time, exclude int64) ([]engine.Issue, error) {
	return s.Store.IssuesByFingerprint(fp, since, exclude)
}
func (s *Source) IssuesOfRuleSince(rule int64, since time.Time) ([]engine.Issue, error) {
	return s.Store.IssuesOfRuleSince(rule, since)
}
func (s *Source) IssueGateState(id int64) (channels.GateDecision, channels.GateDecision, bool, error) {
	return s.Store.IssueGateState(id)
}
func (s *Source) GateDecisions(f channels.GateFilter) ([]channels.GateDecision, error) {
	return s.Store.GateDecisions(f)
}
func (s *Source) GateFeedbackExamples(rule int64, n int) ([]channels.GateExample, error) {
	return s.Store.GateFeedbackExamples(rule, n)
}

// Rule reads the rules once per Source, so one bundle costs one rules query.
func (s *Source) Rule(id int64) (engine.Rule, bool, error) {
	s.once.Do(func() {
		rs, err := s.Store.ListRules()
		s.err = err
		s.rules = make(map[int64]engine.Rule, len(rs))
		for _, r := range rs {
			s.rules[r.ID] = r
		}
	})
	r, ok := s.rules[id]
	return r, ok, s.err
}

// Parents lists the nodes the node depends on: the targets of its links.
func (s *Source) Parents(node string) []string {
	if s.Links == nil {
		return nil
	}
	var out []string
	for _, l := range s.Links() {
		if l.From == node && l.To != node && dependency(l.Type) {
			out = append(out, l.To)
		}
	}
	return out
}

// ItemAttributes is the value and the attributes JSON of an item.
func (s *Source) ItemAttributes(node, key string) (string, json.RawMessage, bool) {
	if s.Item == nil {
		return "", nil, false
	}
	it, ok := s.Item(node, key)
	if !ok {
		return "", nil, false
	}
	return it.Value, it.Attributes, true
}

// ItemValue is the current value and unit of an item.
func (s *Source) ItemValue(node, key string) (string, string, bool) {
	if s.Item == nil {
		return "", "", false
	}
	it, ok := s.Item(node, key)
	if !ok {
		return "", "", false
	}
	return it.Value, it.Unit, true
}

// dependency reports whether a link type means the node depends on its
// target (the others only watch or feed it).
func dependency(typ string) bool {
	switch typ {
	case topo.RunsOn, topo.PoweredBy, topo.NetworkVia, topo.MemberOf:
		return true
	}
	return false
}
