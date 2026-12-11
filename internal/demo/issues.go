package demo

import (
	"fmt"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/tracker"
)

// IssueRepo is what SeedIssues needs from the store.
type IssueRepo interface {
	ListRules() ([]engine.Rule, error)
	InsertIssue(engine.Issue, engine.Event) (engine.Issue, error)
	UpdateIssue(engine.Issue) error
	AddEvent(issueID int64, e engine.Event) error
	InsertFold(engine.Fold) (engine.Fold, error)
	DeleteIssuesByFingerprintPrefix(prefix string) error
	SetNote(issueID int64, number int, file string) error
}

// FingerprintPrefix marks the sample issues of -demo. Their fingerprints
// match no rule signal, so the engine keeps them as they are seeded.
const FingerprintPrefix = "demo:"

type seedEvent struct {
	ago  time.Duration
	kind string
	who  string
	text string
}

type seedIssue struct {
	key, title, node, severity, state string
	opened                            time.Duration // ago
	snoozedFor                        time.Duration // from now, snoozed only
	resolvedAgo                       time.Duration // resolved only
	ackedAgo                          time.Duration // 0: never acknowledged
	number                            int           // vault note number; 0: no note yet
	note                              string        // the note's file name
	availability                      bool
	update                            bool // raised by the image update rule (informational)
	children                          []string
	events                            []seedEvent
}

// samples cover every lamp state of the stack light: a new warning (yellow
// blinks), a critical in a maintenance window (red steady, white), an agent
// answer not yet seen (yellow steady, blue blinks), a new critical (red
// blinks), a snoozed warning (yellow steady), an ignored and a resolved
// issue. The triage states are all there: idle, thinking, answered, failed.
var samples = []seedIssue{
	{key: "temp", title: "wren CPU temperature at 74 °C", node: "wren", severity: "warning", state: engine.StateOpen,
		opened: 14 * time.Minute,
		events: []seedEvent{
			{14 * time.Minute, engine.EvRaised, "core", "Raised: temperature above 70 °C for 5 min, now 74 °C"},
			{13 * time.Minute, engine.EvComment, "core", "Paged on Telegram"},
		}},
	{key: "attic", title: "sw-attic unreachable", node: "sw-attic", severity: "critical", state: engine.StateOpen,
		opened: 12 * time.Minute, ackedAgo: 10 * time.Minute, availability: true, children: []string{"ap-loft", "finch"},
		events: []seedEvent{
			{12 * time.Minute, engine.EvRaised, "core", "Raised: no answer to ping, 3 probes"},
			{12 * time.Minute, engine.EvFolded, "core", "Folded in ap-loft and finch, reached through sw-attic"},
			{11 * time.Minute, engine.EvComment, "core", "Paging held: maintenance window Attic switch firmware"},
		}},
	{key: "kestrel", title: "kestrel sdb failing", node: "kestrel", severity: "critical", state: engine.StateOpen,
		opened: 300 * time.Minute, ackedAgo: 295 * time.Minute, number: 41, note: "41 kestrel sdb failing.md",
		events: []seedEvent{
			{300 * time.Minute, engine.EvRaised, "core", "Raised: disk health score 10, below 30"},
			{298 * time.Minute, engine.EvComment, "alex", "Asked the agent"},
			{298 * time.Minute, engine.EvTriageStarted, "core", "Triage started: triage"},
			{295 * time.Minute, engine.EvAgentNote, "triage", "sdb has 312 reallocated and 8 pending sectors and failed its last extended self-test. md1 keeps running on sda alone if sdb drops out. Order a 4 TB replacement and start the rebuild when it arrives; the restic repository is already copied off the box"},
		}},
	// The earlier opening of the same issue: it shares the note and number
	// of "tank", so the issue page lists it under earlier occurrences.
	{key: "tank-prev", title: "orion tank checksum errors", node: "orion", severity: "warning", state: engine.StateResolved,
		opened: 74 * time.Hour, resolvedAgo: 73 * time.Hour, ackedAgo: 74*time.Hour - 5*time.Minute, number: 43, note: "43 orion tank checksum errors.md",
		events: []seedEvent{
			{74 * time.Hour, engine.EvRaised, "core", "Raised: a tank member reports 4 checksum errors"},
			{73 * time.Hour, engine.EvRecovered, "core", "Recovered: error counters cleared after a scrub"},
		}},
	{key: "tank", title: "orion tank checksum errors", node: "orion", severity: "warning", state: engine.StateOpen,
		opened: 135 * time.Minute, ackedAgo: 130 * time.Minute, number: 43, note: "43 orion tank checksum errors.md",
		events: []seedEvent{
			{135 * time.Minute, engine.EvRaised, "core", "Raised: a tank member reports 23 checksum errors"},
			{130 * time.Minute, engine.EvComment, "alex", "Scrub is running; checking the error counters again tomorrow"},
		}},
	{key: "heron", title: "heron unreachable", node: "heron", severity: "warning", state: engine.StateOpen,
		opened: 3 * 24 * time.Hour, availability: true, ackedAgo: 3*24*time.Hour - 20*time.Minute,
		events: []seedEvent{
			{3 * 24 * time.Hour, engine.EvRaised, "core", "Raised: no answer to ping, 3 probes"},
			{3*24*time.Hour - 20*time.Minute, engine.EvComment, "alex", "Power supply died, waiting for a new one"},
		}},
	{key: "immich-ml", title: "nimbus / immich / immich-ml restarting", node: "nimbus.immich-ml", severity: "warning", state: engine.StateOpen,
		opened: 50 * time.Minute, ackedAgo: 45 * time.Minute, number: 44, note: "44 nimbus immich-ml restart loop.md",
		events: []seedEvent{
			{50 * time.Minute, engine.EvRaised, "core", "Raised: 14 restarts, the latest 4 min ago"},
			{46 * time.Minute, engine.EvTriageStarted, "core", "Triage started: triage"},
			{44 * time.Minute, engine.EvTriageFailed, "core", "Triage failed: triage: the model request timed out after 120 s"},
		}},
	{key: "paperless", title: "nimbus / paperless / paperless-web unhealthy", node: "nimbus.paperless-web", severity: "warning", state: engine.StateSnoozed,
		opened: 278 * time.Minute, snoozedFor: 4 * time.Hour, ackedAgo: 270 * time.Minute,
		events: []seedEvent{
			{278 * time.Minute, engine.EvRaised, "core", "Raised: health check failing for 2 min"},
			{270 * time.Minute, engine.EvDecision, "alex", "Snoozed for 8 h"},
		}},
	{key: "upd-grafana", title: "nimbus / grafana / grafana image update available", node: "nimbus.grafana", severity: "warning", state: engine.StateOpen,
		opened: 7 * time.Hour, update: true,
		events: []seedEvent{
			{7 * time.Hour, engine.EvRaised, "core", "Raised: a newer image of grafana/grafana:11.3 is available"},
		}},
	{key: "scratch", title: "orion / scratch at 82 %", node: "orion", severity: "warning", state: engine.StateIgnored,
		opened: 30 * time.Hour, ackedAgo: 29 * time.Hour,
		events: []seedEvent{
			{30 * time.Hour, engine.EvRaised, "core", "Raised: used above 80 % for 5 min"},
			{29 * time.Hour, engine.EvDecision, "alex", "Ignored"},
		}},
	{key: "ap-garden", title: "ap-garden unreachable", node: "ap-garden", severity: "critical", state: engine.StateResolved,
		opened: 30 * time.Hour, resolvedAgo: 29 * time.Hour, ackedAgo: 30*time.Hour - 5*time.Minute, availability: true,
		events: []seedEvent{
			{30 * time.Hour, engine.EvRaised, "core", "Raised: no answer to ping, 3 probes"},
			{29 * time.Hour, engine.EvRecovered, "core", "Recovered: answers again"},
		}},
}

// The samples carry no triage_requested event and no run left open: the
// triage service would take the first as a new request at every start (the
// samples are reinserted after its cursor) and close the second as cut off
// by a restart.

// SeedIssues replaces the sample issues of -demo, timed around now. Call
// it after the default rules are seeded and before the engine loads.
func SeedIssues(repo IssueRepo, now time.Time) error {
	now = now.UTC().Truncate(time.Second)
	if err := repo.DeleteIssuesByFingerprintPrefix(FingerprintPrefix); err != nil {
		return err
	}
	rules, err := repo.ListRules()
	if err != nil {
		return err
	}
	var avail, threshold, update int64
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		if r.Informational && update == 0 {
			update = r.ID
		}
		if r.Type == engine.TypeAvailability && avail == 0 {
			avail = r.ID
		}
		if r.Type == engine.TypeThreshold && threshold == 0 {
			threshold = r.ID
		}
	}
	if avail == 0 {
		avail = threshold
	}
	if threshold == 0 {
		threshold = avail
	}
	if avail == 0 {
		return nil // no enabled rule: the engine would close the samples at once
	}
	if err := seedMemoryIssue(repo, rules, now); err != nil {
		return err
	}
	for _, s := range samples {
		rule := threshold
		if s.availability {
			rule = avail
		}
		if s.update && update != 0 {
			rule = update
		}
		p := engine.Issue{
			Fingerprint: FingerprintPrefix + s.key, RuleID: rule, Node: s.node, Root: s.node, Title: s.title,
			State: s.state, Severity: s.severity, Opened: now.Add(-s.opened), Reminded: now.Add(-s.opened),
		}
		if s.state == engine.StateSnoozed {
			p.SnoozedUntil = now.Add(s.snoozedFor)
		}
		if s.state == engine.StateResolved {
			p.Resolved = now.Add(-s.resolvedAgo)
		}
		if s.ackedAgo > 0 {
			p.AcknowledgedAt = now.Add(-s.ackedAgo)
		}
		first := s.events[0]
		saved, err := repo.InsertIssue(p, engine.Event{At: now.Add(-first.ago), Kind: first.kind, Who: first.who, Text: first.text})
		if err != nil {
			return fmt.Errorf("demo issue %s: %w", s.key, err)
		}
		for _, e := range s.events[1:] {
			if err := repo.AddEvent(saved.ID, engine.Event{At: now.Add(-e.ago), Kind: e.kind, Who: e.who, Text: e.text}); err != nil {
				return err
			}
		}
		if s.number > 0 {
			if err := repo.SetNote(saved.ID, s.number, s.note); err != nil {
				return fmt.Errorf("demo note %s: %w", s.key, err)
			}
		}
		for _, c := range s.children {
			if _, err := repo.InsertFold(engine.Fold{IssueID: saved.ID, Fingerprint: FingerprintPrefix + s.key + ":" + c, RuleID: rule,
				Node: HostID(c), Name: c, Title: c + " unreachable", At: p.Opened, Ended: p.Opened.Add(time.Minute)}); err != nil {
				return err
			}
		}
	}
	return nil
}

// NoteFields are the note fields the demo shows for every numbered sample
// issue, in place of reading a vault.
func NoteFields(int64) (tracker.NoteFields, bool, error) {
	return tracker.NoteFields{Status: "open", Priority: "medium", NextAction: "Check the SMART report and the replacement order"}, true, nil
}

// IssueLister lists issues the way the engine does.
type IssueLister interface {
	Issues(all bool) ([]engine.Issue, error)
}

// Samples lists only the sample issues of -demo. In -demo the engine
// also runs the default rules over the sample hosts and the imported map,
// whose nodes go stale between runs; those issues would contradict the
// fixed sample hosts, so the demo lists show the samples alone. Keep, when
// set, lets more through: the issues of the sample containers, which are
// fed live (RunContainers).
type Samples struct {
	Of   IssueLister
	Keep func(engine.Issue) bool
}

func (s Samples) Issues(all bool) ([]engine.Issue, error) {
	ps, err := s.Of.Issues(all)
	if err != nil {
		return nil, err
	}
	out := make([]engine.Issue, 0, len(ps))
	for _, p := range ps {
		if strings.HasPrefix(p.Fingerprint, FingerprintPrefix) || IsOverrideSample(p) || (s.Keep != nil && s.Keep(p)) {
			out = append(out, p)
		}
	}
	return out, nil
}

// OverrideRepo is what SeedOverrides needs from the store.
type OverrideRepo interface {
	ListRules() ([]engine.Rule, error)
	PutOverride(ruleID int64, o engine.Override) error
}

// SeedOverrides gives -demo one per-node limit, replaced at each start: the
// "Memory usage" rule raises above 90 %, but orion raises above 95 %.
// Call it after the default rules are seeded.
func SeedOverrides(repo OverrideRepo, now time.Time) error {
	rules, err := repo.ListRules()
	if err != nil {
		return err
	}
	for _, r := range rules {
		if r.Name != "Memory usage" || r.Type != engine.TypeThreshold {
			continue
		}
		return repo.PutOverride(r.ID, engine.Override{
			Node: "orion", Raise: "[VALUE] > 95",
			SetBy: "alex", SetAt: now.UTC().Truncate(time.Second).Add(-overrideAge), Source: "web",
		})
	}
	return nil
}

// Item and node of the sample issue that shows a per-node limit.
const (
	overrideNode = "orion"
	overrideKey  = "memory_used"
)

// IsOverrideSample reports whether the issue is on item memory_used of
// orion, the one -demo seeds under the node's own limit (the rule is not
// checked: no other rule of the demo matches that item). Its
// fingerprint is the engine's own, so the engine continues it; Samples keeps
// it for that reason.
func IsOverrideSample(p engine.Issue) bool {
	return p.Node == overrideNode && p.ItemKey == overrideKey && p.RuleID != 0
}

// seedMemoryIssue replaces the open "Memory usage" issue of orion: it
// raised above 90 %, then the owner gave the node its own raise above 95 %
// (SeedOverrides), and the value (about 93 %) sits between the limits, so
// the issue stays open. It carries the fingerprint the engine computes for
// rule, node and item, so the engine keeps it rather than closing it or
// opening a second one.
func seedMemoryIssue(repo IssueRepo, rules []engine.Rule, now time.Time) error {
	for _, r := range rules {
		if r.Name != "Memory usage" || r.Type != engine.TypeThreshold || !r.Enabled {
			continue
		}
		fp := fmt.Sprintf("%d|%s|%s", r.ID, overrideNode, overrideKey)
		if err := repo.DeleteIssuesByFingerprintPrefix(fp); err != nil {
			return err
		}
		p := engine.Issue{
			Fingerprint: fp, RuleID: r.ID, Node: overrideNode, ItemKey: overrideKey, Root: overrideNode,
			Title: "orion Memory used at 93 %", State: engine.StateOpen, Severity: engine.SevWarning,
			Opened: now.Add(-3 * time.Hour), Reminded: now.Add(-3 * time.Hour),
		}
		saved, err := repo.InsertIssue(p, engine.Event{At: now.Add(-3 * time.Hour), Kind: engine.EvRaised, Who: "core",
			Text: "Raised: [VALUE] > 90 held for 10m (now 93 %)"})
		if err != nil {
			return fmt.Errorf("demo memory issue: %w", err)
		}
		return repo.AddEvent(saved.ID, engine.Event{At: now.Add(-overrideAge), Kind: engine.EvRuleChanged, Who: "alex",
			Text: "Limit for orion changed: raise > 95 for 10m (was > 90), clear < 80 for 10m"})
	}
	return nil
}

// overrideAge is how long before start the demo override was set.
const overrideAge = 2 * time.Hour
