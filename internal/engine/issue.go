package engine

import "time"

const (
	StateOpen     = "open"
	StateSnoozed  = "snoozed"
	StateIgnored  = "ignored"
	StateResolved = "resolved"
)

// Event kinds.
const (
	EvRaised    = "raised"
	EvWorse     = "worse"
	EvBetter    = "better"
	EvReminder  = "reminder"
	EvDecision  = "decision"
	EvRecovered = "recovered"
	EvClosed    = "closed"
	EvComment   = "comment"
	EvFolded    = "folded"   // a child's issue folded into this one
	EvUnfolded  = "unfolded" // a folded child recovered or got its own issue
	// EvRuleChanged records a change of the limits that apply to the issue.
	// It never pages.
	EvRuleChanged = "rule_changed"
	// EvReported records a changed message of a script's report on an open
	// issue (at most one per 10 minutes). It never pages.
	EvReported = "reported"
	// EvGateHold records that the notification gate held a paging event
	// ("Held: <reason>"). It never pages and no rule routes it.
	EvGateHold = "gate_hold"
)

// Event is one line of an issue's thread. Who is core or me.
type Event struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	Who  string    `json:"who"`
	Text string    `json:"text"`
}

// Issue keeps the JSON shape the front end already reads (see
// internal/demo.Issue) and adds the fields the engine needs.
type Issue struct {
	ID           int64     `json:"id"`
	Title        string    `json:"title"`
	Severity     string    `json:"severity"`
	Root         string    `json:"root"`
	Children     []string  `json:"children"`
	Opened       time.Time `json:"opened"`
	SnoozedUntil time.Time `json:"snoozedUntil,omitzero"`
	Triage       string    `json:"triage"`
	// Ref is "#<number>" when the issue has a vault note, else Local.
	Ref string `json:"ref"`
	// Local is always "L<id>".
	Local string `json:"local"`
	// Number is the vault note number; 0 without a note.
	Number int `json:"number"`
	// Note is the note's file name.
	Note string `json:"note,omitempty"`
	// NoteLink is filled by the API and the outbox, never stored.
	NoteLink string  `json:"noteLink,omitempty"`
	Events   []Event `json:"events"`

	State       string    `json:"state"`
	Fingerprint string    `json:"fingerprint"`
	RuleID      int64     `json:"ruleId"`
	Node        string    `json:"node"`
	ItemKey     string    `json:"itemKey"`
	Resolved    time.Time `json:"resolved,omitzero"`
	Reminded    time.Time `json:"-"` // last raise or reminder, for the 24 h reminder
	// AcknowledgedAt is when the owner last opened the issue's page or
	// took a decision on it (stack light); zero until then.
	AcknowledgedAt time.Time `json:"acknowledgedAt,omitzero"`
	// Informational is set from the issue's rule: the issue is shown
	// apart and does not count as open (see Rule.Informational).
	Informational bool `json:"informational"`
	// HeldUntil is set on read while the issue's node is held.
	HeldUntil time.Time `json:"heldUntil,omitzero"`

	// Webhook repeat state, in memory only (rebuilt from the events at Load).
	// lastMessage is the message the issue already shows; lastRaisedText is
	// the text of a raised event read at Load, which ends in " - " and the
	// message but cannot be split safely; lastReportedAt is the time of the
	// latest raised or reported event; pendingMessage waits for the 10 minute
	// limit.
	lastMessage    string
	lastRaisedText string
	lastReportedAt time.Time
	pendingMessage string
	// clearing is set while the item's clear condition holds (a clear delay
	// has not yet run out); a pending message is not written then.
	clearing bool
}

// Active reports whether the issue still holds its fingerprint.
func (p *Issue) Active() bool { return p.State != StateResolved }

// Repo is what the engine needs from the store. All methods are safe to call
// from the engine's lock.
type Repo interface {
	ListRules() ([]Rule, error)
	InsertRule(Rule) (Rule, error)
	UpdateRule(Rule) error
	DeleteRule(id int64) error
	// SeedRules inserts the rules once: only if no seeding was recorded and
	// the table is empty. It records the seeding either way.
	SeedRules([]Rule) error

	ActiveIssues() ([]Issue, error)
	// Issues lists issues newest first, with their events. Without all,
	// only open and snoozed ones.
	Issues(all bool) ([]Issue, error)
	Issue(id int64) (Issue, bool, error)
	// IssueIDsByNumber lists the issues whose vault note has the number,
	// newest first.
	IssueIDsByNumber(n int) ([]int64, error)
	InsertIssue(Issue, Event) (Issue, error)
	UpdateIssue(Issue) error
	AddEvent(issueID int64, e Event) error

	// Folds: which child fingerprints are folded into which issue.
	InsertFold(Fold) (Fold, error)
	EndFold(id int64, at time.Time) error
	ActiveFolds() ([]Fold, error)
}

// Fold records that a child's raise (rule, node, item key) was folded into
// the issue of a down ancestor instead of opening an issue of its own.
// Name is the child node's name, listed in the issue's children.
type Fold struct {
	ID          int64
	IssueID     int64
	Fingerprint string
	RuleID      int64
	Node        string
	ItemKey     string
	Name        string
	Title       string
	At          time.Time
	Ended       time.Time
}
