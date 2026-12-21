package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// The notification gate's tables: gate_decisions, gate_feedback and
// telegram_actions, plus the gated and held statuses of deliveries
// (migration 0037).

// Make sure the store satisfies the gate.
var _ channels.GateStore = (*Store)(nil)

const gateDecisionCols = `id, event_id, issue_id, rule_id, channels, decision, reason, confidence, source, target, model,
	cost_usd, latency_ms, attach_to, group_key, supersedes, run_id, applied, created_ms`

func insertGateDecision(x execer, d channels.NewGateDecision, now time.Time) (int64, error) {
	chans := d.Channels
	if chans == nil {
		chans = []string{}
	}
	cj, err := json.Marshal(chans)
	if err != nil {
		return 0, err
	}
	res, err := x.Exec(`INSERT INTO gate_decisions (event_id, issue_id, rule_id, channels, decision, reason, confidence, source, target, model,
		cost_usd, latency_ms, attach_to, group_key, supersedes, run_id, created_ms) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.EventID, d.IssueID, d.RuleID, string(cj), d.Decision, d.Reason, d.Confidence, d.Source, d.Target, d.Model,
		d.CostUSD, d.LatencyMS, d.AttachTo, d.GroupKey, d.Supersedes, d.RunID, ms(now))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// decisionScan holds the scan targets of one gate_decisions row in the
// order of gateDecisionCols; finish fills the converted fields.
type decisionScan struct {
	d       *channels.GateDecision
	chans   string
	applied int
	created int64
}

func newDecisionScan(d *channels.GateDecision) *decisionScan { return &decisionScan{d: d} }

func (x *decisionScan) dest() []any {
	d := x.d
	return []any{&d.ID, &d.EventID, &d.IssueID, &d.RuleID, &x.chans, &d.Decision, &d.Reason, &d.Confidence, &d.Source, &d.Target, &d.Model,
		&d.CostUSD, &d.LatencyMS, &d.AttachTo, &d.GroupKey, &d.Supersedes, &d.RunID, &x.applied, &x.created}
}

func (x *decisionScan) finish() error {
	x.d.Created = fromMS(x.created)
	x.d.Applied = x.applied != 0
	var err error
	if x.d.Channels, err = listFromJSON(x.chans); err != nil {
		return fmt.Errorf("gate decision %d channels: %w", x.d.ID, err)
	}
	return nil
}

func (s *Store) queryGateDecisions(q string, args ...any) ([]channels.GateDecision, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []channels.GateDecision{}
	for rows.Next() {
		var d channels.GateDecision
		x := newDecisionScan(&d)
		if err := rows.Scan(x.dest()...); err != nil {
			return nil, err
		}
		if err := x.finish(); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// GatedDue lists the deliveries waiting for the gate whose deadline is still
// ahead of now, oldest first, with the issue's rule (id and type), node and
// severity. Rows at or past their deadline are left to ReleaseGatedPast.
// limit 0 means 200.
func (s *Store) GatedDue(now time.Time, limit int) ([]channels.GatedDelivery, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.Query(`SELECT d.id, d.issue_id, d.event_id, d.channel, d.kind, coalesce(p.rule_id, 0), coalesce(r.type, ''),
		coalesce(p.node, ''), coalesce(p.severity, ''), d.created_ms, d.gate_until_ms
		FROM deliveries d LEFT JOIN issues p ON p.id = d.issue_id LEFT JOIN rules r ON r.id = p.rule_id
		WHERE d.status = 'gated' AND d.gate_until_ms > ? ORDER BY d.id LIMIT ?`, ms(now), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []channels.GatedDelivery{}
	for rows.Next() {
		var g channels.GatedDelivery
		var created, until int64
		if err := rows.Scan(&g.ID, &g.IssueID, &g.EventID, &g.Channel, &g.Kind, &g.RuleID, &g.RuleType, &g.Node, &g.Severity, &created, &until); err != nil {
			return nil, err
		}
		g.Created, g.GateUntil = fromMS(created), fromMS(until)
		out = append(out, g)
	}
	return out, rows.Err()
}

// IssueGatedUntil is the latest deadline of the issue's deliveries still
// gated; zero when none is.
func (s *Store) IssueGatedUntil(issueID int64) (time.Time, error) {
	var until int64
	err := s.db.QueryRow(`SELECT coalesce(max(gate_until_ms), 0) FROM deliveries WHERE issue_id = ? AND status = 'gated'`, issueID).Scan(&until)
	return fromMS(until), err
}

// GateCounts counts the fail-open decisions kept (sources fail-open and cap;
// pruned with the gate retention), the deliveries waiting for the gate and
// the unresolved issues held at now.
func (s *Store) GateCounts(now time.Time) (channels.GateCounts, error) {
	var c channels.GateCounts
	if err := s.db.QueryRow(`SELECT count(*) FROM gate_decisions WHERE source IN ('fail-open', 'cap')`).Scan(&c.FailOpen); err != nil {
		return c, err
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM deliveries WHERE status = 'gated'`).Scan(&c.Gated); err != nil {
		return c, err
	}
	held, err := s.HeldOpen(now)
	c.HeldOpen = len(held)
	return c, err
}

// DecideGated stores d and moves the listed deliveries that are still gated
// to status, naming d as their decision, in one transaction. status is
// StatusPending for a notify and StatusHeld for a hold or an attach; a
// mismatch, or a delivery of another event than d.EventID, is an error and
// stores nothing. A hold moves only rows whose deadline is still after now,
// so a hold never lands past the deadline. The decision is stored even when
// no row moved (the timeout release came first), marked not applied, so it
// counts as no gate state; applied counts the rows that moved.
func (s *Store) DecideGated(deliveryIDs []int64, d channels.NewGateDecision, status string, now time.Time) (int, error) {
	switch {
	case status == channels.StatusPending && d.Decision == channels.GateNotify:
	case status == channels.StatusHeld && (d.Decision == channels.GateHold || d.Decision == channels.GateAttach):
	default:
		return 0, fmt.Errorf("gate: decision %q with status %q; want notify with pending, hold or attach with held", d.Decision, status)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	in, args := idList(deliveryIDs)
	if len(deliveryIDs) > 0 {
		var other int
		if err := tx.QueryRow(`SELECT count(*) FROM deliveries WHERE id IN (`+in+`) AND event_id <> ?`, append(args, d.EventID)...).Scan(&other); err != nil {
			return 0, err
		}
		if other > 0 {
			return 0, fmt.Errorf("gate: %d of the deliveries belong to another event than %d", other, d.EventID)
		}
	}
	id, err := insertGateDecision(tx, d, now)
	if err != nil {
		return 0, err
	}
	n := int64(0)
	if len(deliveryIDs) > 0 {
		q := `UPDATE deliveries SET status = ?, next_ms = ?, gate_decision_id = ? WHERE id IN (` + in + `) AND status = 'gated'`
		qargs := append([]any{status, ms(now), id}, args...)
		if status == channels.StatusHeld {
			q += ` AND gate_until_ms > ?`
			qargs = append(qargs, ms(now))
		}
		res, err := tx.Exec(q, qargs...)
		if err != nil {
			return 0, err
		}
		if n, err = res.RowsAffected(); err != nil {
			return 0, err
		}
	}
	if n == 0 {
		if _, err := tx.Exec(`UPDATE gate_decisions SET applied = 0 WHERE id = ?`, id); err != nil {
			return 0, err
		}
	}
	return int(n), tx.Commit()
}

// ReleaseHeld stores a release (d, a notify from the late review, the
// maximum hold or the owner) for each hold that held one of the listed
// deliveries, and settles those still held. Each release is d with the
// event, issue, rule and channels of its hold's moved rows and Supersedes
// set to that hold, so every released row points at the release of its own
// event. A release pages once per issue and channel: the newest released row
// of an issue on a channel whose kind the gate judges (raised, worse,
// reminder, unfolded), or the newest row when the channel has none of those,
// goes pending, due now; the other released rows go superseded and are never
// sent. When the page covers more than one held event of its issue on its
// channel, its release's reason ends with "(covers N held events)". It returns how many rows moved, pending and superseded; when
// none was still held it stores nothing. A d that is not a notify is an
// error and stores nothing.
func (s *Store) ReleaseHeld(deliveryIDs []int64, d channels.NewGateDecision, now time.Time) (int, error) {
	if d.Decision != channels.GateNotify {
		return 0, fmt.Errorf("gate: a release is a notify, not %q", d.Decision)
	}
	if len(deliveryIDs) == 0 {
		return 0, nil
	}
	in, args := idList(deliveryIDs)
	return s.releaseHeld(`d.id IN (`+in+`)`, args, d, now)
}

// ReleaseHeldOf is ReleaseHeld for every delivery still held by one of the
// listed decisions.
func (s *Store) ReleaseHeldOf(decisionIDs []int64, d channels.NewGateDecision, now time.Time) (int, error) {
	if d.Decision != channels.GateNotify {
		return 0, fmt.Errorf("gate: a release is a notify, not %q", d.Decision)
	}
	if len(decisionIDs) == 0 {
		return 0, nil
	}
	in, args := idList(decisionIDs)
	return s.releaseHeld(`d.gate_decision_id IN (`+in+`)`, args, d, now)
}

// releasePages are the event kinds a release prefers as its page: the kinds
// the gate judges. A follow kind (better, recovered, closed) pages only when
// the release holds no judged row on the channel.
var releasePages = map[string]bool{engine.EvRaised: true, engine.EvWorse: true, engine.EvReminder: true, engine.EvUnfolded: true}

func (s *Store) releaseHeld(where string, args []any, d channels.NewGateDecision, now time.Time) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT d.id, d.gate_decision_id, d.event_id, d.issue_id, d.channel, d.kind, coalesce(g.rule_id, 0)
		FROM deliveries d LEFT JOIN gate_decisions g ON g.id = d.gate_decision_id
		WHERE `+where+` AND d.status = 'held' ORDER BY d.id`, args...)
	if err != nil {
		return 0, err
	}
	// One release per hold (a held row without a decision gets one per
	// event).
	type key struct{ hold, event int64 }
	type group struct {
		d   channels.NewGateDecision
		ids []int64
	}
	type line struct {
		issue int64
		ch    string
	}
	var order []key
	groups := map[key]*group{}
	// newest is the newest released row per issue and channel, judged is
	// the newest of a judged kind; the page is judged, or newest when the
	// line has none. events counts the released events per line.
	newest := map[line]int64{}
	judged := map[line]int64{}
	events := map[line]map[int64]bool{}
	pageLine := map[int64]line{}
	for rows.Next() {
		var id, hold, event, issue, rule int64
		var ch, kind string
		if err := rows.Scan(&id, &hold, &event, &issue, &ch, &kind, &rule); err != nil {
			rows.Close()
			return 0, err
		}
		k := key{hold, event}
		if hold != 0 {
			k.event = 0
		}
		g := groups[k]
		if g == nil {
			rd := d
			rd.EventID, rd.IssueID, rd.Supersedes, rd.Channels = event, issue, hold, nil
			if rule != 0 {
				rd.RuleID = rule
			}
			g = &group{d: rd}
			groups[k] = g
			order = append(order, k)
		}
		g.d.Channels = append(g.d.Channels, ch)
		g.ids = append(g.ids, id)
		l := line{issue, ch}
		newest[l] = id // rows come oldest first
		if releasePages[kind] {
			judged[l] = id
		}
		if events[l] == nil {
			events[l] = map[int64]bool{}
		}
		events[l][event] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	pages := map[int64]bool{}
	for l, id := range newest {
		if j, ok := judged[l]; ok {
			id = j
		}
		pages[id] = true
		pageLine[id] = l
	}
	total := int64(0)
	for _, k := range order {
		g := groups[k]
		var page, rest []int64
		covers := 0
		for _, id := range g.ids {
			if pages[id] {
				page = append(page, id)
				covers = max(covers, len(events[pageLine[id]]))
			} else {
				rest = append(rest, id)
			}
		}
		if n := covers; n > 1 {
			g.d.Reason = strings.TrimSpace(fmt.Sprintf("%s (covers %d held events)", g.d.Reason, n))
		}
		id, err := insertGateDecision(tx, g.d, now)
		if err != nil {
			return 0, err
		}
		for _, part := range []struct {
			ids []int64
			q   string
		}{
			{page, `UPDATE deliveries SET status = 'pending', next_ms = ?, gate_decision_id = ?`},
			{rest, `UPDATE deliveries SET status = 'superseded', done_ms = ?, gate_decision_id = ?`},
		} {
			if len(part.ids) == 0 {
				continue
			}
			in, iargs := idList(part.ids)
			res, err := tx.Exec(part.q+` WHERE id IN (`+in+`) AND status = 'held'`, append([]any{ms(now), id}, iargs...)...)
			if err != nil {
				return 0, err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return 0, err
			}
			total += n
		}
	}
	if total == 0 {
		return 0, nil
	}
	return int(total), tx.Commit()
}

// ReleaseGatedPast moves every gated delivery whose deadline is at or before
// now to pending, due now, with one fail-open decision per event (covering
// the event's released channels). It returns the released delivery ids.
func (s *Store) ReleaseGatedPast(now time.Time) ([]int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT d.id, d.issue_id, d.event_id, d.channel, d.created_ms, d.gate_until_ms, coalesce(p.rule_id, 0)
		FROM deliveries d LEFT JOIN issues p ON p.id = d.issue_id
		WHERE d.status = 'gated' AND d.gate_until_ms <= ? ORDER BY d.id`, ms(now))
	if err != nil {
		return nil, err
	}
	type group struct {
		d   channels.NewGateDecision
		ids []int64
	}
	var order []int64
	byEvent := map[int64]*group{}
	for rows.Next() {
		var id, issue, event, created, until, rule int64
		var ch string
		if err := rows.Scan(&id, &issue, &event, &ch, &created, &until, &rule); err != nil {
			rows.Close()
			return nil, err
		}
		g := byEvent[event]
		if g == nil {
			wait := time.Duration(until-created) * time.Millisecond
			g = &group{d: channels.NewGateDecision{EventID: event, IssueID: issue, RuleID: rule, Decision: channels.GateNotify,
				Source: channels.GateSourceFailOpen, Reason: "gate did not decide within " + wait.String()}}
			byEvent[event] = g
			order = append(order, event)
		}
		g.d.Channels = append(g.d.Channels, ch)
		g.ids = append(g.ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []int64
	for _, ev := range order {
		g := byEvent[ev]
		did, err := insertGateDecision(tx, g.d, now)
		if err != nil {
			return nil, err
		}
		in, args := idList(g.ids)
		if _, err := tx.Exec(`UPDATE deliveries SET status = 'pending', next_ms = ?, gate_decision_id = ? WHERE id IN (`+in+`) AND status = 'gated'`,
			append([]any{ms(now), did}, args...)...); err != nil {
			return nil, err
		}
		out = append(out, g.ids...)
	}
	return out, tx.Commit()
}

// IssueGateState returns the issue's first and newest applied gate
// decisions; ok is false when the gate has not decided on the issue yet.
func (s *Store) IssueGateState(issueID int64) (first, last channels.GateDecision, ok bool, err error) {
	ds, err := s.queryGateDecisions(`SELECT `+gateDecisionCols+` FROM gate_decisions WHERE issue_id = ?
		AND id IN ((SELECT min(id) FROM gate_decisions WHERE issue_id = ? AND applied = 1),
		           (SELECT max(id) FROM gate_decisions WHERE issue_id = ? AND applied = 1))
		ORDER BY id`, issueID, issueID, issueID)
	if err != nil || len(ds) == 0 {
		return first, last, false, err
	}
	return ds[0], ds[len(ds)-1], true, nil
}

// GateDecisions lists the decisions f selects, newest first.
func (s *Store) GateDecisions(f channels.GateFilter) ([]channels.GateDecision, error) {
	var where []string
	var args []any
	if f.Decision != "" {
		where, args = append(where, "g.decision = ?"), append(args, f.Decision)
	}
	if f.Source != "" {
		where, args = append(where, "g.source = ?"), append(args, f.Source)
	}
	if !f.Since.IsZero() {
		where, args = append(where, "g.created_ms >= ?"), append(args, ms(f.Since))
	}
	if f.RuleID != 0 {
		where, args = append(where, "g.rule_id = ?"), append(args, f.RuleID)
	}
	if f.IssueID != 0 {
		where, args = append(where, "g.issue_id = ?"), append(args, f.IssueID)
	}
	if f.BeforeID != 0 {
		where, args = append(where, "g.id < ?"), append(args, f.BeforeID)
	}
	if f.Open {
		where = append(where, `g.decision IN ('hold', 'attach') AND g.applied = 1
			AND NOT EXISTS (SELECT 1 FROM gate_decisions x WHERE x.supersedes = g.id)
			AND EXISTS (SELECT 1 FROM issues p WHERE p.id = g.issue_id AND p.state <> 'resolved')`)
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 200
	}
	q := `SELECT ` + prefixCols("g.", gateDecisionCols) + ` FROM gate_decisions g`
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, " AND ")
	}
	q += ` ORDER BY g.id DESC LIMIT ?`
	return s.queryGateDecisions(q, append(args, limit)...)
}

func prefixCols(p, cols string) string {
	parts := strings.Split(cols, ",")
	for i, c := range parts {
		parts[i] = p + strings.TrimSpace(c)
	}
	return strings.Join(parts, ", ")
}

// GateDecision returns one decision by id.
func (s *Store) GateDecision(id int64) (channels.GateDecision, bool, error) {
	ds, err := s.queryGateDecisions(`SELECT `+gateDecisionCols+` FROM gate_decisions WHERE id = ?`, id)
	if err != nil || len(ds) == 0 {
		return channels.GateDecision{}, false, err
	}
	return ds[0], true, nil
}

// AddGateFeedback stores a verdict on a decision and returns its id.
func (s *Store) AddGateFeedback(f channels.NewGateFeedback, now time.Time) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO gate_feedback (decision_id, verdict, origin, actor, via, note, created_ms) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		f.DecisionID, f.Verdict, f.Origin, f.Actor, f.Via, f.Note, ms(now))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

const gateFeedbackCols = `f.id, f.decision_id, f.verdict, f.origin, f.actor, f.via, f.note, f.created_ms`

func scanGateFeedback(sc interface{ Scan(...any) error }, extra ...any) (channels.GateFeedback, error) {
	var f channels.GateFeedback
	var created int64
	err := sc.Scan(append([]any{&f.ID, &f.DecisionID, &f.Verdict, &f.Origin, &f.Actor, &f.Via, &f.Note, &created}, extra...)...)
	f.Created = fromMS(created)
	return f, err
}

// GateFeedbackOf lists the verdicts on a decision, oldest first.
func (s *Store) GateFeedbackOf(decisionID int64) ([]channels.GateFeedback, error) {
	rows, err := s.db.Query(`SELECT `+gateFeedbackCols+` FROM gate_feedback f WHERE f.decision_id = ? ORDER BY f.id`, decisionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []channels.GateFeedback{}
	for rows.Next() {
		f, err := scanGateFeedback(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GateFeedbackExamples lists at most n verdicts on decisions of a rule (0:
// any rule) for the gate prompt: first a late page the owner marked noise,
// then the owner's other verdicts, then the late review's, each newest first.
func (s *Store) GateFeedbackExamples(ruleID int64, n int) ([]channels.GateExample, error) {
	if n <= 0 {
		return []channels.GateExample{}, nil
	}
	q := `SELECT ` + gateFeedbackCols + `, ` + prefixCols("g.", gateDecisionCols) + `
		FROM gate_feedback f JOIN gate_decisions g ON g.id = f.decision_id`
	args := []any{}
	if ruleID != 0 {
		q += ` WHERE g.rule_id = ?`
		args = append(args, ruleID)
	}
	q += ` ORDER BY CASE
			WHEN f.origin = 'owner' AND f.verdict = 'noise' AND g.source = 'late_review' THEN 0
			WHEN f.origin = 'owner' THEN 1
			ELSE 2 END, f.created_ms DESC, f.id DESC LIMIT ?`
	rows, err := s.db.Query(q, append(args, n)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []channels.GateExample{}
	for rows.Next() {
		var e channels.GateExample
		x := newDecisionScan(&e.Decision)
		f, err := scanGateFeedback(rows, x.dest()...)
		if err != nil {
			return nil, err
		}
		if err := x.finish(); err != nil {
			return nil, err
		}
		e.Feedback = f
		out = append(out, e)
	}
	return out, rows.Err()
}

// HeldOpen lists the unresolved issues whose newest applied gate decision
// made at or before now is a hold, oldest issue first. FirstHold is the first
// applied hold after the issue's newest applied notify (the start of the
// current held stretch), so a page followed by a new hold starts again.
func (s *Store) HeldOpen(now time.Time) ([]channels.HeldIssue, error) {
	t := ms(now)
	rows, err := s.db.Query(`SELECT p.id, p.rule_id, p.severity, p.state, f.id, f.created_ms, `+prefixCols("g.", gateDecisionCols)+`
		FROM issues p
		JOIN gate_decisions g ON g.id = (SELECT max(x.id) FROM gate_decisions x
			WHERE x.issue_id = p.id AND x.applied = 1 AND x.created_ms <= ?)
		JOIN gate_decisions f ON f.id = (SELECT min(h.id) FROM gate_decisions h
			WHERE h.issue_id = p.id AND h.applied = 1 AND h.created_ms <= ? AND h.decision IN ('hold', 'attach')
			  AND h.id > coalesce((SELECT max(n.id) FROM gate_decisions n
			                       WHERE n.issue_id = p.id AND n.applied = 1 AND n.created_ms <= ? AND n.decision = 'notify'), 0))
		WHERE p.state <> 'resolved' AND g.decision IN ('hold', 'attach')
		ORDER BY p.id`, t, t, t)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []channels.HeldIssue{}
	for rows.Next() {
		var h channels.HeldIssue
		var first int64
		x := newDecisionScan(&h.Last)
		if err := rows.Scan(append([]any{&h.IssueID, &h.RuleID, &h.Severity, &h.State, &h.FirstHold, &first}, x.dest()...)...); err != nil {
			return nil, err
		}
		if err := x.finish(); err != nil {
			return nil, err
		}
		h.FirstHoldAt = fromMS(first)
		out = append(out, h)
	}
	return out, rows.Err()
}

// HoldsSince counts the applied hold decisions made at or after t.
func (s *Store) HoldsSince(t time.Time) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM gate_decisions WHERE decision IN ('hold', 'attach') AND applied = 1 AND created_ms >= ?`, ms(t)).Scan(&n)
	return n, err
}

// GateRunsToday counts the gate's AI requests on a UTC day ("2006-01-02"):
// the distinct run ids of that day's decisions, applied or not. A request
// tried on two targets is one run; ai_spend would count it twice.
func (s *Store) GateRunsToday(day string) (int, error) {
	start, err := time.Parse("2006-01-02", day)
	if err != nil {
		return 0, fmt.Errorf("gate runs: day %q: %w", day, err)
	}
	var n int
	err = s.db.QueryRow(`SELECT count(DISTINCT run_id) FROM gate_decisions WHERE run_id <> '' AND created_ms >= ? AND created_ms < ?`,
		ms(start), ms(start.Add(24*time.Hour))).Scan(&n)
	if err != nil {
		return 0, err
	}
	// Requests counted by CountGateRun (no decision carries their run id).
	var extra sql.NullInt64
	if err := s.db.QueryRow(`SELECT CAST(value AS INTEGER) FROM meta WHERE key = ?`, gateRunsKey+day).Scan(&extra); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	return n + int(extra.Int64), nil
}

// newActionToken is 16 random bytes, base64url without padding (22
// characters).
func newActionToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// MintAction stores a button and returns its token, always generated here
// (a.Token is ignored). A button already stored for the same channel,
// delivery, notice, action and decision keeps its token while it has not
// expired at a.Created, used or not, so a retried send reuses it and a used
// one-shot button stays used. An expired row is replaced by a fresh token;
// a press on the old message then reads UseUnknown.
func (s *Store) MintAction(a channels.TelegramAction) (string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var tok string
	var expires int64
	err = tx.QueryRow(`SELECT token, expires_ms FROM telegram_actions
		WHERE channel = ? AND delivery_id = ? AND notice_id = ? AND action = ? AND decision_id = ?`,
		a.Channel, a.DeliveryID, a.NoticeID, a.Action, a.DecisionID).Scan(&tok, &expires)
	switch {
	case err == nil:
		if expires > ms(a.Created) {
			return tok, nil
		}
		if _, err := tx.Exec(`DELETE FROM telegram_actions WHERE token = ?`, tok); err != nil {
			return "", err
		}
	case !errors.Is(err, sql.ErrNoRows):
		return "", err
	}
	if tok, err = newActionToken(); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`INSERT INTO telegram_actions (token, action, channel, issue_id, decision_id, delivery_id, notice_id, data, one_shot, created_ms, expires_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, tok, a.Action, a.Channel, a.IssueID, a.DecisionID, a.DeliveryID, a.NoticeID, a.Data,
		b2i(a.OneShot), ms(a.Created), ms(a.Expires)); err != nil {
		return "", err
	}
	return tok, tx.Commit()
}

// UseAction looks a pressed token up and, when the press may act, marks it
// used by by at now. Results: UseUnknown (no such token), UseExpired (now at
// or after its expiry), UseUsed (a one-shot button pressed before), UseOK.
// The action is returned for every result but UseUnknown.
//
// A one-shot button is marked used before its effect runs. A caller whose
// effect fails after UseOK must not leave the owner unpaged: a "Page me" or
// "All fine" whose release fails logs an error and the page goes out by the
// late review and the maximum hold, which still apply.
func (s *Store) UseAction(token string, now time.Time, by string) (channels.TelegramAction, channels.UseResult, error) {
	var a channels.TelegramAction
	var oneShot int
	var created, expires, used int64
	err := s.db.QueryRow(`SELECT token, action, channel, issue_id, decision_id, delivery_id, notice_id, data, one_shot, created_ms, expires_ms, used_ms, used_by
		FROM telegram_actions WHERE token = ?`, token).Scan(&a.Token, &a.Action, &a.Channel, &a.IssueID, &a.DecisionID, &a.DeliveryID, &a.NoticeID,
		&a.Data, &oneShot, &created, &expires, &used, &a.UsedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return channels.TelegramAction{}, channels.UseUnknown, nil
	}
	if err != nil {
		return a, channels.UseUnknown, err
	}
	a.OneShot, a.Created, a.Expires, a.Used = oneShot != 0, fromMS(created), fromMS(expires), fromMS(used)
	if ms(now) >= expires {
		return a, channels.UseExpired, nil
	}
	// The condition makes two presses of a one-shot button race safely.
	res, err := s.db.Exec(`UPDATE telegram_actions SET used_ms = ?, used_by = ? WHERE token = ? AND (one_shot = 0 OR used_ms = 0)`, ms(now), by, token)
	if err != nil {
		return a, channels.UseUnknown, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return a, channels.UseUsed, nil
	}
	a.Used, a.UsedBy = now.UTC(), by
	return a, channels.UseOK, nil
}

// DecisionSentNothing reports whether every delivery that names the decision
// was superseded: a release that only settled older rows and paged nothing.
// A decision no delivery names reports false.
func (s *Store) DecisionSentNothing(id int64) (bool, error) {
	var all, superseded int
	err := s.db.QueryRow(`SELECT count(*), coalesce(sum(status = 'superseded'), 0) FROM deliveries WHERE gate_decision_id = ?`, id).Scan(&all, &superseded)
	return all > 0 && all == superseded, err
}
