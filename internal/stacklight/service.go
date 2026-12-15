package stacklight

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

// SettingsKey is the key of the stack light settings in the settings table.
const SettingsKey = "stacklight"

// SettingsStore is the generic settings table (internal/store).
type SettingsStore interface {
	Setting(key string) (json.RawMessage, bool, error)
	PutSetting(key string, value json.RawMessage) error
}

// Issues lists the open and snoozed issues with their events.
type Issues interface {
	Issues(all bool) ([]engine.Issue, error)
}

// Maintenance answers whether a window holds paging for a node, and
// whether any window is on.
type Maintenance interface {
	Muted(node string, at time.Time) bool
	AnyActive(at time.Time) bool
}

// RuleMutes answers whether a rule's paging is held at a time. The engine
// implements it.
type RuleMutes interface {
	RuleMuted(id int64, at time.Time) bool
}

// Service holds the settings and computes towers from the live facts.
type Service struct {
	Store SettingsStore
	// Issues, Nodes and Maint are the sources; Maint may be nil.
	Issues Issues
	// Nodes lists the nodes that get a tower: the hosts of the fleet table.
	Nodes func() []NodeFacts
	Maint Maintenance
	// Rules says whether a rule is muted; may be nil.
	Rules RuleMutes
	Now   func() time.Time
	Log   *slog.Logger

	mu       sync.Mutex
	settings Settings
	subs     map[chan struct{}]struct{}
}

// Load reads the stored settings; without any it keeps the defaults. A
// stored value that no longer validates is replaced by the defaults and
// logged, so a bad row cannot switch the light off.
func (sv *Service) Load() error {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	sv.settings = Default()
	if sv.Store == nil {
		return nil
	}
	raw, ok, err := sv.Store.Setting(SettingsKey)
	if err != nil || !ok {
		return err
	}
	s, err := Parse(raw)
	if err != nil {
		if sv.Log != nil {
			sv.Log.Warn("stack light settings ignored: invalid, using defaults", "err", err)
		}
		return nil
	}
	sv.settings = s
	if err := s.CheckBroker(); err != nil && sv.Log != nil {
		sv.Log.Warn("stack light settings name a broker that is gone; it is reported at each publish until the setting is changed", "err", err)
	}
	return nil
}

// Parse reads settings JSON over the defaults, so a field left out keeps
// its default, and validates the result.
func Parse(raw []byte) (Settings, error) { return ParseOver(Default(), raw) }

// ParseOver reads settings JSON over base: a PUT may send only the fields
// it changes.
func ParseOver(base Settings, raw []byte) (Settings, error) {
	s := base
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return Settings{}, fmt.Errorf("settings: %v", err)
	}
	return s, s.Validate()
}

// Settings returns the current settings.
func (sv *Service) Settings() Settings {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	if sv.settings.Lamps == 0 {
		return Default()
	}
	return sv.settings
}

// Put validates and stores new settings, then tells subscribers.
func (sv *Service) Put(s Settings) (Settings, error) {
	if err := s.Validate(); err != nil {
		return Settings{}, err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return Settings{}, err
	}
	if sv.Store != nil {
		if err := sv.Store.PutSetting(SettingsKey, raw); err != nil {
			return Settings{}, err
		}
	}
	sv.mu.Lock()
	sv.settings = s
	for ch := range sv.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	sv.mu.Unlock()
	return s, nil
}

// Subscribe returns a channel signalled after the settings change.
func (sv *Service) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	sv.mu.Lock()
	if sv.subs == nil {
		sv.subs = map[chan struct{}]struct{}{}
	}
	sv.subs[ch] = struct{}{}
	sv.mu.Unlock()
	return ch, func() {
		sv.mu.Lock()
		delete(sv.subs, ch)
		sv.mu.Unlock()
	}
}

func (sv *Service) now() time.Time {
	if sv.Now != nil {
		return sv.Now()
	}
	return time.Now().UTC()
}

func (sv *Service) muted(node string, at time.Time) bool {
	return sv.Maint != nil && node != "" && sv.Maint.Muted(node, at)
}

// Facts converts engine issues at the current time.
func (sv *Service) Facts(ps []engine.Issue) []IssueFacts {
	now := sv.now()
	out := make([]IssueFacts, 0, len(ps))
	for _, p := range ps {
		node := p.Node
		if node == "" {
			node = p.Root
		}
		f := FromIssue(p, sv.muted(node, now))
		f.RuleMuted = sv.Rules != nil && p.RuleID != 0 && sv.Rules.RuleMuted(p.RuleID, now)
		out = append(out, f)
	}
	return out
}

// IssueTower is the tower of one issue with the current settings.
func (sv *Service) IssueTower(p engine.Issue) Tower {
	return ForIssue(sv.Settings(), sv.Facts([]engine.Issue{p})[0])
}

// Snapshot is every tower at one moment.
type Snapshot struct {
	Settings Settings
	Estate   Tower
	// Nodes maps node id to its tower, in the order of NodeList.
	Nodes    map[string]Tower
	NodeList []NodeFacts
}

// Snapshot computes the estate and node towers with s, or with the
// current settings when s is nil (the Settings preview passes a draft).
func (sv *Service) Snapshot(s *Settings) (Snapshot, error) {
	set := sv.Settings()
	if s != nil {
		set = *s
	}
	var ps []engine.Issue
	if sv.Issues != nil {
		var err error
		if ps, err = sv.Issues.Issues(false); err != nil {
			return Snapshot{}, err
		}
	}
	facts := sv.Facts(ps)
	now := sv.now()
	var nodes []NodeFacts
	if sv.Nodes != nil {
		nodes = sv.Nodes()
	}
	for i := range nodes {
		nodes[i].Maintenance = sv.muted(nodes[i].ID, now)
	}
	byNode := NodeIssues(facts)
	snap := Snapshot{Settings: set, Nodes: make(map[string]Tower, len(nodes)), NodeList: nodes}
	for _, n := range nodes {
		snap.Nodes[n.ID] = ForNode(set, n, IssuesOf(byNode, n))
	}
	windowOn := sv.Maint != nil && sv.Maint.AnyActive(now)
	snap.Estate = ForEstate(set, nodes, facts, windowOn)
	return snap, nil
}
