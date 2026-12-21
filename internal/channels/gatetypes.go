package channels

import "time"

// Delivery statuses of the notification gate. A gated delivery waits for the
// gate's decision until GateUntil, then goes out anyway (fail-open). A held
// delivery was held by the gate and is sent only when released. A superseded
// delivery was held and then released together with a newer held delivery of
// its issue on the same channel: the newer one carries the page and this one
// is never sent (a final status, like sent and failed).
const (
	StatusGated      = "gated"
	StatusHeld       = "held"
	StatusSuperseded = "superseded"
)

// Delivery statuses of the burst cap and the flood guard (migration 0038). A
// capped delivery was over the burst cap of its rule and node and waits for
// the window's follow-up notice. A flooded delivery was over the flood
// ceiling of its channel and waits for the hour's summary. A covered delivery
// is final and never sent on its own: another page or a summary notice listed
// it, or it is the recovery of an issue that was only ever listed.
const (
	StatusCapped  = "capped"
	StatusFlooded = "flooded"
	StatusCovered = "covered"
)

// Gate decisions.
const (
	GateNotify = "notify"
	GateHold   = "hold"
	// GateAttach is accepted in the schema; phase 1 stores it as a hold.
	GateAttach = "attach"
)

// Sources of a gate decision: who or what decided.
const (
	GateSourceAI         = "ai"          // the AI answered
	GateSourceRule       = "rule"        // the rule's gate mode is always or never
	GateSourceFailOpen   = "fail-open"   // the gate failed or did not decide in time
	GateSourceCap        = "cap"         // the daily run budget or a spend cap was reached
	GateSourcePaused     = "paused"      // gate.paused_until is in the future
	GateSourceFollow     = "follow"      // a kind that follows the issue's first decision
	GateSourceLateReview = "late_review" // the late review paged a held event
	GateSourceMaxHold    = "max_hold"    // the maximum hold paged a held event
	GateSourceReleased   = "released"    // the owner released a held event
)

// Feedback verdicts on a gate decision, and their origins.
const (
	VerdictMissed = "missed"  // a hold that should have paged
	VerdictOKHold = "ok_hold" // a hold that was right
	VerdictNoise  = "noise"   // a page that should have been held
	VerdictUseful = "useful"  // a page that was right

	FeedbackOwner    = "owner"
	FeedbackAIReview = "ai_review"
)

// Telegram button actions.
const (
	ActionAck     = "ack"
	ActionSnooze  = "snooze"
	ActionUseful  = "useful"
	ActionNoise   = "noise"
	ActionPageMe  = "page_me"
	ActionAllFine = "all_fine"
	ActionGateOff = "gate_off"
	ActionTest    = "test"
)

// NewGateDecision is a gate decision about one event, before it is stored.
// Channels are the channel ids it covers: the event's paging deliveries on
// those channels carry the decision's id.
type NewGateDecision struct {
	EventID    int64    `json:"eventId"`
	IssueID    int64    `json:"issueId"`
	RuleID     int64    `json:"ruleId"`
	Channels   []string `json:"channels"`
	Decision   string   `json:"decision"` // GateNotify, GateHold or GateAttach
	Reason     string   `json:"reason"`
	Confidence string   `json:"confidence,omitempty"`
	Source     string   `json:"source"` // a GateSource* value
	Target     string   `json:"target,omitempty"`
	Model      string   `json:"model,omitempty"`
	CostUSD    float64  `json:"costUsd"`
	LatencyMS  int64    `json:"latencyMs"`
	AttachTo   int64    `json:"attachTo,omitempty"`
	GroupKey   string   `json:"groupKey,omitempty"`
	// Supersedes is the hold a late page or a release replaces.
	Supersedes int64 `json:"supersedes,omitempty"`
	// RunID is shared by the decisions of one AI request; empty when no
	// request was made (rule, paused, follow, cap, timeout release). A
	// fail-open decision after a request that was sent (every target failed,
	// an answer that did not parse) carries the request's RunID too, so a
	// failing AI still spends the daily run budget.
	RunID string `json:"runId,omitempty"`
}

// GateDecision is a stored gate decision.
type GateDecision struct {
	ID int64 `json:"id"`
	NewGateDecision
	// Applied is false for a decision that moved no delivery (the timeout
	// release came first). Such a decision is kept for the record and is no
	// gate state: HeldOpen, HoldsSince, IssueGateState and the Open filter
	// skip it.
	Applied bool      `json:"applied"`
	Created time.Time `json:"created"`
}

// GateFilter selects gate decisions; zero fields do not filter. Results are
// newest first.
type GateFilter struct {
	Decision string
	Source   string
	Since    time.Time
	RuleID   int64
	IssueID  int64
	// BeforeID keeps decisions with a smaller id: the next page of a list
	// starts before the last id of the previous one.
	BeforeID int64
	// Open keeps applied holds that no later decision superseded, on issues
	// that are not resolved.
	Open bool
	// Limit caps the result; 0 means 200.
	Limit int
}

// GatedDelivery is a delivery waiting for the gate, with what the gate
// worker needs to batch it.
type GatedDelivery struct {
	ID      int64
	IssueID int64
	EventID int64
	Channel string
	Kind    string
	RuleID  int64
	// RuleType is the rule's type (engine.TypeAvailability picks the
	// availability batch window and timeout); empty when the rule is gone.
	RuleType  string
	Node      string
	Severity  string
	Created   time.Time
	GateUntil time.Time
}

// NewGateFeedback is a verdict on a decision, before it is stored.
type NewGateFeedback struct {
	DecisionID int64
	Verdict    string // a Verdict* value
	Origin     string // FeedbackOwner or FeedbackAIReview
	Actor      string
	Via        string // ui, telegram, mcp, late_review
	Note       string
}

// GateFeedback is a stored verdict on a decision.
type GateFeedback struct {
	ID         int64     `json:"id"`
	DecisionID int64     `json:"decisionId"`
	Verdict    string    `json:"verdict"`
	Origin     string    `json:"origin"`
	Actor      string    `json:"actor,omitempty"`
	Via        string    `json:"via,omitempty"`
	Note       string    `json:"note,omitempty"`
	Created    time.Time `json:"created"`
}

// GateExample is a decision with a verdict on it, as the gate prompt shows
// past judgements.
type GateExample struct {
	Decision GateDecision
	Feedback GateFeedback
}

// HeldIssue is an unresolved issue whose newest gate decision is a hold.
type HeldIssue struct {
	IssueID  int64
	RuleID   int64
	Severity string
	State    string
	// FirstHold is the first applied hold after the issue's newest applied
	// notify: the start of the current held stretch. FirstHoldAt is its time.
	FirstHold   int64
	FirstHoldAt time.Time
	Last        GateDecision
}

// TelegramAction is the stored meaning of one inline button. Token is the
// opaque value in the button's callback data; nothing else in the callback
// data is trusted. The store generates it: MintAction ignores Token.
type TelegramAction struct {
	Token      string
	Action     string // an Action* value
	Channel    string
	IssueID    int64
	DecisionID int64
	DeliveryID int64
	NoticeID   int64
	// Data is free JSON; all_fine keeps its decision ids here.
	Data    string
	OneShot bool
	Created time.Time
	Expires time.Time
	Used    time.Time
	UsedBy  string
}

// UseResult says whether a button press may act.
type UseResult string

const (
	UseOK      UseResult = "ok"
	UseUnknown UseResult = "unknown"
	UseExpired UseResult = "expired"
	UseUsed    UseResult = "used"
)

// GateCounts are the gate's self-metrics: fail-open decisions kept (sources
// fail-open and cap), deliveries
// waiting for the gate, and unresolved issues whose newest decision is a hold.
type GateCounts struct {
	FailOpen int
	Gated    int
	HeldOpen int
}

// GateStore is what the notification gate needs from the database: the
// outbox, the gate worker, the backstops, the API and the Telegram buttons
// share it. Every method is implemented by the store; times are stored in
// milliseconds.
type GateStore interface {
	// GatedDue lists the gated deliveries whose deadline is after now, oldest
	// first; rows at or past it belong to ReleaseGatedPast.
	GatedDue(now time.Time, limit int) ([]GatedDelivery, error)
	// DecideGated stores d and moves the listed rows that are still gated to
	// status (StatusPending, due now, for a notify; StatusHeld for a hold or
	// an attach) with d as their decision, in one transaction. A decision
	// that does not match status, or a row of another event, is an error. A
	// hold moves only rows whose deadline is after now. The decision is
	// stored even when no row moved (the timeout release came first), with
	// Applied false; applied counts the moved rows.
	DecideGated(deliveryIDs []int64, d NewGateDecision, status string, now time.Time) (applied int, err error)
	// ReleaseGatedPast moves every gated row whose deadline is at or before
	// now to pending, due now, with one fail-open decision per event, reason
	// "gate did not decide within <deadline - created>". It returns the
	// released delivery ids.
	ReleaseGatedPast(now time.Time) ([]int64, error)
	// ReleaseHeld stores one release per hold that held a listed row still
	// held: d with that hold's event, issue, rule and moved channels, and
	// Supersedes set to the hold. Each row points at the release of its own
	// event. Per issue and channel one row pages (pending, due now): the
	// newest of a judged kind, else the newest; the others go
	// StatusSuperseded. d must be a notify (else an error, nothing stored).
	// It returns how many rows moved, pending and superseded; when none was
	// still held it stores nothing and returns 0.
	ReleaseHeld(deliveryIDs []int64, d NewGateDecision, now time.Time) (int, error)
	// ReleaseHeldOf is ReleaseHeld for every row still held by one of the
	// listed decisions: the release a "Page me", a missed verdict, the late
	// review or the maximum hold makes from a decision id.
	ReleaseHeldOf(decisionIDs []int64, d NewGateDecision, now time.Time) (int, error)
	// IssueGateState is the issue's first and newest applied decision; ok is
	// false before the gate decided anything on the issue.
	IssueGateState(issueID int64) (first, last GateDecision, ok bool, err error)
	// GateDecisions lists the decisions f selects, newest first.
	GateDecisions(f GateFilter) ([]GateDecision, error)
	GateDecision(id int64) (GateDecision, bool, error)
	// DecisionSentNothing is true when every delivery naming the decision
	// was superseded: a release that paged nothing.
	DecisionSentNothing(id int64) (bool, error)
	// AddGateFeedback stores a verdict and returns its id.
	AddGateFeedback(f NewGateFeedback, now time.Time) (int64, error)
	// GateFeedbackOf lists the verdicts on one decision, oldest first.
	GateFeedbackOf(decisionID int64) ([]GateFeedback, error)
	// GateFeedbackExamples lists at most n verdicts on decisions of a rule
	// (0: every rule): a late page the owner marked noise first, then the
	// owner's other verdicts, then the late review's, each newest first.
	GateFeedbackExamples(ruleID int64, n int) ([]GateExample, error)
	// HeldOpen lists the unresolved issues whose newest applied decision
	// made at or before now is a hold, with the first hold of the current
	// held stretch (after the newest applied notify).
	HeldOpen(now time.Time) ([]HeldIssue, error)
	// HoldsSince counts applied hold decisions made at or after t.
	HoldsSince(t time.Time) (int, error)
	// GateRunsToday counts the gate's AI requests on a UTC day
	// ("2006-01-02"): distinct non-empty RunID values of that day's
	// decisions.
	GateRunsToday(day string) (int, error)
	// MintAction stores a button and returns its token, generated by the
	// store (22 characters, base64url; a.Token is ignored). The same
	// channel, delivery, notice, action and decision keep their token while
	// it has not expired at a.Created, used or not, so a retried send reuses
	// it and a used one-shot stays used; an expired row gets a fresh token
	// and a press on the old message reads UseUnknown.
	MintAction(a TelegramAction) (token string, err error)
	// UseAction checks a pressed token at now and marks it used by by when
	// the result is UseOK; a one-shot token works once. It is marked used
	// before the caller's effect runs: when the effect fails after UseOK the
	// caller logs an error, and the late review and the maximum hold still
	// page a held event.
	UseAction(token string, now time.Time, by string) (TelegramAction, UseResult, error)
}
