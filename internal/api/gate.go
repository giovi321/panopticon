package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/triage"
)

const (
	// gateReleaseReason is the reason of the notify decision a "missed"
	// verdict stores when it releases a held page.
	gateReleaseReason = "(released by you)"
	maxGateNote       = 1000
	defaultGateList   = 100
	maxGateList       = 500
	// gatePausedKey is the setting PauseGate writes.
	gatePausedKey = "gate.paused_until"
)

// gateVias are the sources a verdict may come from.
var gateVias = map[string]bool{"ui": true, "telegram": true, "mcp": true, "vault": true, "api": true}

// GateQuery selects gate decisions, as GET /api/gate/decisions reads them
// from the query string. Empty and zero fields do not filter.
type GateQuery struct {
	// Decision is notify, hold or attach.
	Decision string `json:"decision,omitempty"`
	// Source is a decision source such as ai, rule or released.
	Source string `json:"source,omitempty"`
	// Since is an RFC 3339 time or a span before now such as 24h or 7d.
	Since string `json:"since,omitempty"`
	// Rule is a rule id.
	Rule int64 `json:"rule,omitempty"`
	// Issue is an issue ref such as L27.
	Issue string `json:"issue,omitempty"`
	// Open keeps holds nothing has replaced yet, on issues not resolved.
	Open bool `json:"open,omitempty"`
	// Before keeps decisions with a smaller id: the next page starts at the
	// last id of the previous one.
	Before int64 `json:"before,omitempty"`
	// Limit is the most rows, 1 to 500; 0 means 100.
	Limit int `json:"limit,omitempty"`
}

// GateDecisionView is a gate decision as the API shows it: the stored fields
// (flattened), the issue's ref and title when the issue still exists, and the
// verdicts on the decision, oldest first.
type GateDecisionView struct {
	channels.GateDecision
	IssueRef string                  `json:"issueRef,omitempty"`
	Title    string                  `json:"title,omitempty"`
	Node     string                  `json:"node,omitempty"`
	Feedback []channels.GateFeedback `json:"feedback"`
}

// GateFeedbackResult is the answer of a verdict: the stored feedback row and
// how many held deliveries a "missed" verdict released.
type GateFeedbackResult struct {
	ID         int64  `json:"id"`
	DecisionID int64  `json:"decisionId"`
	Verdict    string `json:"verdict"`
	Released   int    `json:"released"`
}

// IssueGateInfo is the gate field of an issue: its newest applied decision.
type IssueGateInfo struct {
	DecisionID int64     `json:"decisionId"`
	Decision   string    `json:"decision"`
	Reason     string    `json:"reason"`
	Source     string    `json:"source"`
	Confidence string    `json:"confidence,omitempty"`
	At         time.Time `json:"at"`
	// Feedback lists the verdicts on that decision, oldest first.
	Feedback []string `json:"feedback,omitempty"`
}

// gateReason is a gate reason as it leaves the API: secrets removed and the
// credentials of URLs masked. Fail-open reasons carry error text of targets,
// which can hold a URL with a token.
func gateReason(r string) string { return maskText(triage.StripSecrets(r)) }

// cleanNote makes a verdict's note one plain line: secrets removed, control
// characters and line breaks collapsed to single spaces. The note reaches the
// gate prompt as an example, where a line break could pose as structure.
func cleanNote(n string) string {
	n = triage.StripSecrets(strings.TrimSpace(n))
	return strings.Join(strings.FieldsFunc(n, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }), " ")
}

func (s *Server) gateReady() error {
	if s.Gate == nil {
		return unavailable("the notification gate is off")
	}
	return nil
}

func (s *Server) gateNow() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// filter turns a query into a store filter, checking every field.
func (q GateQuery) filter(s *Server) (channels.GateFilter, error) {
	f := channels.GateFilter{RuleID: q.Rule, BeforeID: q.Before, Open: q.Open, Limit: q.Limit}
	switch q.Decision {
	case "", channels.GateNotify, channels.GateHold, channels.GateAttach:
		f.Decision = q.Decision
	default:
		return f, invalid("decision must be notify, hold or attach")
	}
	switch q.Source {
	case "", channels.GateSourceAI, channels.GateSourceRule, channels.GateSourceFailOpen, channels.GateSourceCap, channels.GateSourcePaused,
		channels.GateSourceFollow, channels.GateSourceLateReview, channels.GateSourceMaxHold, channels.GateSourceReleased:
		f.Source = q.Source
	default:
		return f, invalid("source is not a gate decision source")
	}
	if q.Rule < 0 || q.Before < 0 {
		return f, invalid("rule and before must not be negative")
	}
	if q.Limit < 0 {
		return f, invalid("limit must not be negative")
	}
	if f.Limit == 0 {
		f.Limit = defaultGateList
	}
	if f.Limit > maxGateList {
		f.Limit = maxGateList
	}
	if q.Since != "" {
		t, err := time.Parse(time.RFC3339, q.Since)
		if err != nil {
			d, derr := parseSpan(q.Since)
			if derr != nil {
				return f, invalid("since must be an RFC 3339 time or a span such as 24h or 7d")
			}
			t = s.gateNow().Add(-d)
		}
		f.Since = t
	}
	if q.Issue != "" {
		if s.Engine == nil {
			return f, unavailable("rule engine is off")
		}
		// A bad ref is engine.ErrInvalid (400), an unknown issue ErrNotFound
		// (404); any other error is the store's and stays a 500.
		id, err := s.Engine.Resolve(q.Issue)
		if err != nil {
			return f, err
		}
		f.IssueID = id
	}
	return f, nil
}

// parseSpan reads a Go duration, plus d for days.
func parseSpan(v string) (time.Duration, error) {
	v = strings.TrimSpace(v)
	if n, ok := strings.CutSuffix(v, "d"); ok {
		days, err := strconv.Atoi(n)
		if err != nil || days <= 0 {
			return 0, errors.New("bad span")
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, errors.New("bad span")
	}
	return d, nil
}

// view adds the issue and the verdicts to stored decisions.
func (s *Server) gateViews(ds []channels.GateDecision) ([]GateDecisionView, error) {
	type facts struct{ ref, title, node string }
	seen := map[int64]*facts{}
	out := make([]GateDecisionView, 0, len(ds))
	fbs, err := s.feedbackFor(ds)
	if err != nil {
		return nil, err
	}
	for _, d := range ds {
		v := GateDecisionView{GateDecision: d, Feedback: []channels.GateFeedback{}}
		if fb := fbs[d.ID]; len(fb) > 0 {
			v.Feedback = fb
		}
		v.Reason = gateReason(v.Reason)
		if s.Engine != nil {
			f, ok := seen[d.IssueID]
			if !ok {
				if p, err := s.Engine.Issue(d.IssueID); err == nil {
					f = &facts{p.Ref, triage.StripSecrets(p.Title), p.Node}
				}
				seen[d.IssueID] = f
			}
			if f != nil {
				v.IssueRef, v.Title, v.Node = f.ref, f.title, f.node
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// feedbackFor reads the verdicts of the decisions: one query when the store
// offers it, one per decision otherwise.
func (s *Server) feedbackFor(ds []channels.GateDecision) (map[int64][]channels.GateFeedback, error) {
	ids := make([]int64, len(ds))
	for i, d := range ds {
		ids[i] = d.ID
	}
	if b, ok := s.Gate.(interface {
		GateFeedbackFor([]int64) (map[int64][]channels.GateFeedback, error)
	}); ok {
		return b.GateFeedbackFor(ids)
	}
	out := map[int64][]channels.GateFeedback{}
	for _, id := range ids {
		fb, err := s.Gate.GateFeedbackOf(id)
		if err != nil {
			return nil, err
		}
		out[id] = fb
	}
	return out, nil
}

// GateDecisions lists gate decisions, newest first, as
// GET /api/gate/decisions does; the MCP tool list_gate_decisions and the
// Telegram buttons call it too (decision 255).
func (s *Server) GateDecisions(q GateQuery) ([]GateDecisionView, error) {
	if err := s.gateReady(); err != nil {
		return nil, err
	}
	f, err := q.filter(s)
	if err != nil {
		return nil, err
	}
	ds, err := s.Gate.GateDecisions(f)
	if err != nil {
		return nil, err
	}
	return s.gateViews(ds)
}

// GateDecision is one gate decision with its verdicts.
func (s *Server) GateDecision(id int64) (GateDecisionView, error) {
	if err := s.gateReady(); err != nil {
		return GateDecisionView{}, err
	}
	d, ok, err := s.Gate.GateDecision(id)
	if err != nil {
		return GateDecisionView{}, err
	}
	if !ok {
		return GateDecisionView{}, fmt.Errorf("%w: gate decision %d", engine.ErrNotFound, id)
	}
	vs, err := s.gateViews([]channels.GateDecision{d})
	if err != nil {
		return GateDecisionView{}, err
	}
	return vs[0], nil
}

// GateFeedback stores the owner's verdict on a decision. A hold or attach
// takes missed and ok_hold, a notify takes noise and useful; anything else is
// refused, as is a decision that moved no delivery and a release that sent
// nothing (all its rows superseded). missed also releases every delivery the
// decision still holds and, while the decision is still open, those of the
// issue's other open holds (a notify decision of source released, reason
// "(released by you)", per hold, superseding it), so the issue pages once
// per channel, and wakes the channel workers. via says where the verdict came from: ui, telegram, mcp,
// vault or api. The actor is read from ctx. The Telegram buttons and the MCP
// tool call it too (decision 255).
func (s *Server) GateFeedback(ctx context.Context, id int64, verdict, note, via string) (GateFeedbackResult, error) {
	if err := s.gateReady(); err != nil {
		return GateFeedbackResult{}, err
	}
	if !gateVias[via] {
		return GateFeedbackResult{}, invalid("via must be ui, telegram, mcp, vault or api")
	}
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > maxGateNote {
		return GateFeedbackResult{}, invalid("note: at most 1000 characters")
	}
	note = cleanNote(note)
	d, ok, err := s.Gate.GateDecision(id)
	if err != nil {
		return GateFeedbackResult{}, err
	}
	if !ok {
		return GateFeedbackResult{}, fmt.Errorf("%w: gate decision %d", engine.ErrNotFound, id)
	}
	held := d.Decision == channels.GateHold || d.Decision == channels.GateAttach
	switch verdict {
	case channels.VerdictMissed, channels.VerdictOKHold:
		if !held {
			return GateFeedbackResult{}, invalid(verdict + " applies to a held event; this decision notified")
		}
	case channels.VerdictNoise, channels.VerdictUseful:
		if held {
			return GateFeedbackResult{}, invalid(verdict + " applies to a page that was sent; this decision held the event")
		}
	default:
		return GateFeedbackResult{}, invalid("verdict must be missed, ok_hold, noise or useful")
	}
	if !d.Applied {
		return GateFeedbackResult{}, invalid("this decision moved no delivery: the gate's time ran out first and the page went out")
	}
	if !held {
		nothing, err := s.Gate.DecisionSentNothing(id)
		if err != nil {
			return GateFeedbackResult{}, err
		}
		if nothing {
			return GateFeedbackResult{}, invalid(verdict + " applies to a page that was sent; this release sent nothing, a newer held event of the issue carried the page")
		}
	}
	released := 0
	if verdict == channels.VerdictMissed {
		// While the judged hold is still open, the issue's other open holds
		// go with it: a release pages one row per channel and supersedes the
		// others, so a later release of the rest would page the issue a
		// second time. A hold a release already ended releases nothing, and
		// never pulls in a newer stretch.
		holds := []int64{id}
		open, err := s.Gate.GateDecisions(channels.GateFilter{IssueID: d.IssueID, Open: true, Limit: 500})
		if err != nil {
			return GateFeedbackResult{}, err
		}
		judgedOpen := false
		for _, o := range open {
			judgedOpen = judgedOpen || o.ID == id
		}
		for _, o := range open {
			if judgedOpen && o.ID != id {
				holds = append(holds, o.ID)
			}
		}
		rel := channels.NewGateDecision{Decision: channels.GateNotify, Reason: gateReleaseReason, Source: channels.GateSourceReleased}
		if released, err = s.Gate.ReleaseHeldOf(holds, rel, s.gateNow()); err != nil {
			return GateFeedbackResult{}, err
		}
		if released > 0 && s.Outbox != nil {
			s.Outbox.Wake()
		}
	}
	// The same verdict again on a decision (a double click, a retried
	// button) stores nothing: the newest owner verdict is the one consumers
	// read, and a repeat would count twice for the "set the gate to always"
	// suggestion and fill the prompt examples with duplicates.
	if prev, err := s.Gate.GateFeedbackOf(id); err != nil {
		return GateFeedbackResult{}, err
	} else {
		for i := len(prev) - 1; i >= 0; i-- {
			if prev[i].Origin != channels.FeedbackOwner {
				continue
			}
			if prev[i].Verdict == verdict {
				return GateFeedbackResult{ID: prev[i].ID, DecisionID: id, Verdict: verdict, Released: released}, nil
			}
			break
		}
	}
	fid, err := s.Gate.AddGateFeedback(channels.NewGateFeedback{DecisionID: id, Verdict: verdict, Origin: channels.FeedbackOwner,
		Actor: actor.From(ctx), Via: via, Note: note}, s.gateNow())
	if err != nil {
		return GateFeedbackResult{}, err
	}
	return GateFeedbackResult{ID: fid, DecisionID: id, Verdict: verdict, Released: released}, nil
}

// IssueGate is the gate field of an issue, or nil before the gate decided
// anything on it (or without a gate store).
func (s *Server) IssueGate(issueID int64) *IssueGateInfo {
	if s.Gate == nil {
		return nil
	}
	_, last, ok, err := s.Gate.IssueGateState(issueID)
	if err != nil {
		slog.Warn("gate state of an issue not read", "issue", issueID, "err", err)
		return nil
	}
	if !ok {
		return nil
	}
	g := &IssueGateInfo{DecisionID: last.ID, Decision: last.Decision, Reason: gateReason(last.Reason), Source: last.Source,
		Confidence: last.Confidence, At: last.Created}
	fb, err := s.Gate.GateFeedbackOf(last.ID)
	if err != nil {
		slog.Warn("gate verdicts of an issue not read", "issue", issueID, "err", err)
	}
	for _, f := range fb {
		g.Feedback = append(g.Feedback, f.Verdict)
	}
	return g
}

// gateDeliveries adds the decision's reason and source to the deliveries a
// gate decision settled.
func (s *Server) gateDeliveries(ds []channels.Record) {
	if s.Gate == nil {
		return
	}
	seen := map[int64]*channels.GateDecision{}
	for i := range ds {
		id := ds[i].GateDecisionID
		if id == 0 {
			continue
		}
		d, ok := seen[id]
		if !ok {
			if g, found, err := s.Gate.GateDecision(id); err == nil && found {
				d = &g
			}
			seen[id] = d
		}
		if d != nil {
			ds[i].GateReason = gateReason(d.Reason)
			ds[i].GateSource = d.Source
		}
	}
}

// PauseGate pages every event the gate judges without the AI until the given
// time, as the setting gate.paused_until does; a zero time ends the pause.
// The actor of ctx is recorded in the settings audit. Setting a pause also
// queues one notice, "Gate paused until <time>", to every paging channel, so
// a pause is never silent; the same pause again and clearing queue none. The
// Telegram "Gate off" button calls it.
func (s *Server) PauseGate(ctx context.Context, until time.Time) error {
	if s.Config == nil || s.ConfigStore == nil {
		return unavailable("settings are not available")
	}
	k, ok := settings.Lookup(gatePausedKey)
	if !ok {
		return errors.New("setting " + gatePausedKey + " is not registered")
	}
	var raw json.RawMessage // nil clears the stored value
	if !until.IsZero() {
		b, err := json.Marshal(until.UTC().Format(time.RFC3339))
		if err != nil {
			return err
		}
		raw = b
	}
	who := actor.From(ctx)
	changed, err := s.writeGatePause(k.Section, raw, who)
	if err != nil {
		return err
	}
	if !changed || until.IsZero() || s.Outbox == nil {
		return nil
	}
	title := "Gate paused until " + until.In(s.Outbox.Zone()).Format("Mon 2 Jan 15:04")
	body := "Every event the gate would judge pages until then. Paused by " + who + "."
	ref := "gate-paused:" + strconv.FormatInt(until.UnixMilli(), 10)
	if err := s.Outbox.Notice(channels.KindGatePaused, title, body, ref); err != nil {
		return fmt.Errorf("gate paused, notice not queued: %w", err)
	}
	return nil
}

// writeGatePause stores the setting and swaps the live settings; changed is
// false when the stored value was already that one.
func (s *Server) writeGatePause(section string, raw json.RawMessage, who string) (changed bool, err error) {
	s.Config.Lock()
	defer s.Config.Unlock()
	cur := s.Config.Get()
	next, err := settings.Candidate(*cur, section, map[string]json.RawMessage{gatePausedKey: raw})
	var blocked settings.ErrNotEditable
	switch {
	case errors.As(err, &blocked):
		// An environment or file pin owns the key: a conflict, not a bad request.
		return false, fmt.Errorf("%w: %v", engine.ErrConflict, err)
	case err != nil:
		return false, invalid(err.Error())
	}
	a, b := cur.Values[gatePausedKey], next.Values[gatePausedKey]
	changed = a.Source != b.Source || !reflect.DeepEqual(a.Value, b.Value)
	row := store.SettingRow{Key: gatePausedKey, Value: raw, Delete: raw == nil}
	if err := s.ConfigStore.PutSettings([]store.SettingRow{row}, who, "api"); err != nil {
		return false, err
	}
	next = next.WithActor(who, gatePausedKey)
	s.Config.Swap(&next, []string{section})
	return changed, nil
}

func (s *Server) gateDecisionsList(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query()
	q := GateQuery{Decision: v.Get("decision"), Source: v.Get("source"), Since: v.Get("since"), Issue: v.Get("issue")}
	var err error
	num := func(name string) int64 {
		raw := v.Get(name)
		if raw == "" || err != nil {
			return 0
		}
		n, perr := strconv.ParseInt(raw, 10, 64)
		if perr != nil {
			err = invalid(name + " must be a number")
		}
		return n
	}
	q.Rule, q.Before, q.Limit = num("rule"), num("before"), int(num("limit"))
	switch v.Get("open") {
	case "", "0", "false":
	case "1", "true":
		q.Open = true
	default:
		err = invalid("open must be 1 or 0")
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	out, err := s.GateDecisions(q)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) gateDecisionGet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	d, err := s.GateDecision(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, d)
}

func (s *Server) gateFeedbackPost(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		Verdict string `json:"verdict"`
		Note    string `json:"note"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	res, err := s.GateFeedback(r.Context(), id, body.Verdict, body.Note, "ui")
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, res)
}
