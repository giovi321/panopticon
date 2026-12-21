package store

import (
	"database/sql"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
)

const cursorKey = "outbox_cursor"

func ms(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func fromMS(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.UnixMilli(v).UTC()
}

// OutboxCursor returns the last event id the dispatcher handled. The first
// call sets it to the newest event, so events from before the outbox existed
// are not sent.
func (s *Store) OutboxCursor() (int64, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, cursorKey).Scan(&v)
	if err == nil {
		return strconv.ParseInt(v, 10, 64)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	var maxID int64
	if err := s.db.QueryRow(`SELECT coalesce(max(id), 0) FROM events`).Scan(&maxID); err != nil {
		return 0, err
	}
	if _, err := s.db.Exec(`INSERT INTO meta (key, value) VALUES (?, ?)`, cursorKey, strconv.FormatInt(maxID, 10)); err != nil {
		return 0, err
	}
	return maxID, nil
}

func scanEvents(rows *sql.Rows) ([]channels.Event, error) {
	defer rows.Close()
	out := []channels.Event{}
	for rows.Next() {
		var e channels.Event
		var at string
		if err := rows.Scan(&e.ID, &e.IssueID, &at, &e.Kind, &e.Who, &e.Text); err != nil {
			return nil, err
		}
		e.At = parseTS(at)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) EventsAfter(after int64, limit int) ([]channels.Event, error) {
	rows, err := s.db.Query(`SELECT id, issue_id, at, kind, actor, body FROM events WHERE id > ? ORDER BY id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	return scanEvents(rows)
}

func (s *Store) Event(id int64) (channels.Event, bool, error) {
	rows, err := s.db.Query(`SELECT id, issue_id, at, kind, actor, body FROM events WHERE id = ?`, id)
	if err != nil {
		return channels.Event{}, false, err
	}
	evs, err := scanEvents(rows)
	if err != nil || len(evs) == 0 {
		return channels.Event{}, false, err
	}
	return evs[0], true, nil
}

func (s *Store) EventsOf(issueID, upTo int64) ([]channels.Event, error) {
	rows, err := s.db.Query(`SELECT id, issue_id, at, kind, actor, body FROM events WHERE issue_id = ? AND id <= ? ORDER BY id`, issueID, upTo)
	if err != nil {
		return nil, err
	}
	return scanEvents(rows)
}

// EventsTail lists the last n events of an issue, oldest first. The index
// events_issue (issue_id, id) covers it.
func (s *Store) EventsTail(issueID int64, n int) ([]channels.Event, error) {
	if n <= 0 {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT id, issue_id, at, kind, actor, body FROM events WHERE issue_id = ? ORDER BY id DESC LIMIT ?`, issueID, n)
	if err != nil {
		return nil, err
	}
	evs, err := scanEvents(rows)
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(evs)-1; i < j; i, j = i+1, j-1 {
		evs[i], evs[j] = evs[j], evs[i]
	}
	return evs, nil
}

func idList(ids []int64) (string, []any) {
	if len(ids) == 0 {
		return "NULL", nil
	}
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i], args[i] = "?", id
	}
	return strings.Join(ph, ","), args
}

func (s *Store) TrackCandidates(ids []int64, upTo int64) ([]channels.Facts, error) {
	in, args := idList(ids)
	q := `SELECT p.id, p.node, p.fingerprint, p.rule_id, p.severity, p.state, p.opened, p.resolved,
		coalesce((SELECT max(e.id) FROM events e WHERE e.issue_id = p.id AND e.id <= ?), 0)
		FROM issues p
		WHERE p.id IN (` + in + `)
		   OR (p.state <> 'resolved' AND NOT EXISTS (SELECT 1 FROM tracked t WHERE t.issue_id = p.id))
		ORDER BY p.id`
	rows, err := s.db.Query(q, append([]any{upTo}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []channels.Facts
	for rows.Next() {
		var f channels.Facts
		var opened, resolved string
		if err := rows.Scan(&f.ID, &f.Node, &f.Fingerprint, &f.RuleID, &f.Severity, &f.State, &opened, &resolved, &f.LastEvent); err != nil {
			return nil, err
		}
		f.Opened, f.Resolved = parseTS(opened), parseTS(resolved)
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) TrackedAmong(ids []int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	in, args := idList(ids)
	rows, err := s.db.Query(`SELECT issue_id FROM tracked WHERE issue_id IN (`+in+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// CountOpened counts the fingerprint's issues opened in [from, to]. Times
// are stored as RFC 3339 in UTC, so they are compared after parsing.
func (s *Store) CountOpened(fp string, from, to time.Time) (int, error) {
	rows, err := s.db.Query(`SELECT opened FROM issues WHERE fingerprint = ?`, fp)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var o string
		if err := rows.Scan(&o); err != nil {
			return 0, err
		}
		t := parseTS(o)
		if !t.Before(from) && !t.After(to) {
			n++
		}
	}
	return n, rows.Err()
}

// ReopenSource is the newest tracked, resolved issue older than exclude.
func (s *Store) ReopenSource(fp string, since time.Time, exclude int64) (int64, bool, error) {
	rows, err := s.db.Query(`SELECT p.id, p.resolved FROM issues p JOIN tracked t ON t.issue_id = p.id
		WHERE p.fingerprint = ? AND p.id < ? AND p.state = 'resolved' ORDER BY p.id DESC`, fp, exclude)
	if err != nil {
		return 0, false, err
	}
	defer rows.Close()
	if !rows.Next() { // only the newest counts
		return 0, false, rows.Err()
	}
	var id int64
	var res string
	if err := rows.Scan(&id, &res); err != nil {
		return 0, false, err
	}
	if t := parseTS(res); !t.IsZero() && !t.Before(since) {
		return id, true, nil
	}
	return 0, false, nil
}

func (s *Store) ReopenOf(issueID int64) (int64, error) {
	var id int64
	err := s.db.QueryRow(`SELECT reopen_of FROM tracked WHERE issue_id = ?`, issueID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

func (s *Store) CommitDispatch(cursor int64, ds []channels.NewDelivery, tracks []channels.Track, dg []channels.DigestEvent, gs []channels.NewGateDecision, now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, t := range tracks {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO tracked (issue_id, fingerprint, at, reason, reopen_of) VALUES (?, ?, ?, ?, ?)`,
			t.IssueID, t.Fingerprint, ts(t.At), t.Reason, t.ReopenOf); err != nil {
			return err
		}
	}
	// Each decision covers its event on its channels.
	type evChan struct {
		event   int64
		channel string
	}
	decided := map[evChan]int64{}
	for _, g := range gs {
		id, err := insertGateDecision(tx, g, now)
		if err != nil {
			return err
		}
		for _, c := range g.Channels {
			decided[evChan{g.EventID, c}] = id
		}
	}
	for _, d := range ds {
		status := dispatchStatus(d, decided[evChan{d.EventID, d.Channel}])
		if d.Status != "" && d.Status != status {
			slog.Warn("gate: delivery stored pending; the status it asked for cannot be honoured", "issue", d.IssueID, "event", d.EventID,
				"channel", d.Channel, "status", d.Status, "gate_until", d.GateUntil)
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO deliveries (issue_id, event_id, channel, kind, status, created_ms, next_ms, gate_until_ms, gate_decision_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, d.IssueID, d.EventID, d.Channel, d.Kind, status, ms(now), ms(now), ms(d.GateUntil),
			decided[evChan{d.EventID, d.Channel}]); err != nil {
			return err
		}
	}
	for _, d := range dg {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO digest_events (rule_id, channel, event_id, due_ms) VALUES (?, ?, ?, ?)`,
			d.RuleID, d.Channel, d.EventID, ms(d.Due)); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		cursorKey, strconv.FormatInt(cursor, 10)); err != nil {
		return err
	}
	return tx.Commit()
}

// dispatchStatus is the status a new delivery starts with. Input the gate
// cannot honour fails open to pending: an unknown status, a gated row
// without a deadline, a held row without a decision.
func dispatchStatus(d channels.NewDelivery, decision int64) string {
	switch {
	case d.Status == channels.StatusGated && !d.GateUntil.IsZero():
		return channels.StatusGated
	case d.Status == channels.StatusHeld && decision != 0:
		return channels.StatusHeld
	}
	return channels.StatusPending
}

// Due keeps an issue's order on a channel: a delivery waits for older ones
// that are pending or gated (waiting for the notification gate). A held
// delivery does not block: it may never be sent. Nor do capped, flooded and
// covered ones: they wait for a summary or are listed already. Each row
// carries its issue's rule and node and its gate decision's source, for the
// burst cap.
func (s *Store) Due(channel string, now time.Time, limit int) ([]channels.Pending, error) {
	rows, err := s.db.Query(`SELECT d.id, d.issue_id, d.event_id, d.channel, d.kind, d.attempts, d.gate_decision_id,
		  coalesce((SELECT g.source FROM gate_decisions g WHERE g.id = d.gate_decision_id), ''), coalesce(p.rule_id, 0), coalesce(p.node, '')
		FROM deliveries d LEFT JOIN issues p ON p.id = d.issue_id
		WHERE d.channel = ? AND d.status = 'pending' AND d.next_ms <= ?
		  AND NOT EXISTS (SELECT 1 FROM deliveries e WHERE e.channel = d.channel AND e.issue_id = d.issue_id
		                  AND e.status IN ('pending', 'gated') AND e.id < d.id)
		ORDER BY d.id LIMIT ?`, channel, ms(now), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []channels.Pending
	for rows.Next() {
		var p channels.Pending
		if err := rows.Scan(&p.ID, &p.IssueID, &p.EventID, &p.Channel, &p.Kind, &p.Attempts, &p.GateDecisionID, &p.GateSource, &p.RuleID, &p.Node); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) RecordAttempt(id int64, at time.Time, sendErr string, status string, next time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ok := sendErr == ""
	if _, err := tx.Exec(`INSERT INTO delivery_attempts (delivery_id, at_ms, ok, error) VALUES (?, ?, ?, ?)`,
		id, ms(at), b2i(ok), sendErr); err != nil {
		return err
	}
	done := int64(0)
	if status != channels.StatusPending {
		done = ms(at)
	}
	if _, err := tx.Exec(`UPDATE deliveries SET attempts = attempts + 1, status = ?, next_ms = ?, done_ms = ?, last_error = ? WHERE id = ?`,
		status, ms(next), done, sendErr, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Deliveries(issueID int64) ([]channels.Record, error) {
	rows, err := s.db.Query(`SELECT id, event_id, channel, kind, status, created_ms, next_ms, done_ms, last_error, gate_until_ms, gate_decision_id
		FROM deliveries WHERE issue_id = ? ORDER BY id`, issueID)
	if err != nil {
		return nil, err
	}
	out := []channels.Record{}
	for rows.Next() {
		var r channels.Record
		var created, next, done, until int64
		if err := rows.Scan(&r.ID, &r.EventID, &r.Channel, &r.Kind, &r.Status, &created, &next, &done, &r.LastError, &until, &r.GateDecisionID); err != nil {
			rows.Close()
			return nil, err
		}
		r.Created, r.Done = fromMS(created), fromMS(done)
		if r.Status == channels.StatusPending {
			r.NextAt = fromMS(next)
		}
		if r.Status == channels.StatusGated {
			r.GateUntil = fromMS(until)
		}
		r.Attempts = []channels.Attempt{}
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		rows, err := s.db.Query(`SELECT at_ms, ok, error FROM delivery_attempts WHERE delivery_id = ? ORDER BY id`, out[i].ID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var a channels.Attempt
			var at int64
			var ok int
			if err := rows.Scan(&at, &ok, &a.Error); err != nil {
				rows.Close()
				return nil, err
			}
			a.At, a.OK = fromMS(at), ok != 0
			out[i].Attempts = append(out[i].Attempts, a)
		}
		rows.Close()
	}
	return out, nil
}

// Make sure the store satisfies the outbox.
var _ channels.Store = (*Store)(nil)

// Backlog counts the deliveries and notices still pending, retries
// included, and returns the creation time of the oldest; zero when none.
func (s *Store) Backlog() (int, time.Time, error) {
	var n int
	var oldest sql.NullInt64
	err := s.db.QueryRow(`SELECT COUNT(*), MIN(created_ms) FROM (
		SELECT created_ms FROM deliveries WHERE status = 'pending'
		UNION ALL SELECT created_ms FROM notices WHERE status = 'pending')`).Scan(&n, &oldest)
	if err != nil {
		return 0, time.Time{}, err
	}
	if !oldest.Valid {
		return n, time.Time{}, nil
	}
	return n, fromMS(oldest.Int64), nil
}

// ChannelOutbox counts a channel's deliveries and notices per status and
// lists the newest limit of them, newest first.
func (s *Store) ChannelOutbox(channel string, limit int) (channels.ChannelOutbox, error) {
	out := channels.ChannelOutbox{Channel: channel, Deliveries: []channels.ChannelDelivery{}}
	rows, err := s.db.Query(`SELECT status, count(*), coalesce(min(CASE WHEN status = 'pending' THEN created_ms END), 0) FROM (
		SELECT status, created_ms FROM deliveries WHERE channel = ?
		UNION ALL SELECT status, created_ms FROM notices WHERE channel = ?) GROUP BY status`, channel, channel)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var st string
		var n int
		var oldest int64
		if err := rows.Scan(&st, &n, &oldest); err != nil {
			rows.Close()
			return out, err
		}
		switch st {
		case channels.StatusPending:
			out.Counts.Pending = n
			out.OldestPending = fromMS(oldest)
		case channels.StatusSent:
			out.Counts.Sent = n
		case channels.StatusFailed:
			out.Counts.Failed = n
		case channels.StatusGated:
			out.Counts.Gated = n
		case channels.StatusHeld:
			out.Counts.Held = n
		case channels.StatusSuperseded:
			out.Counts.Superseded = n
		case channels.StatusCapped:
			out.Counts.Capped = n
		case channels.StatusCovered:
			out.Counts.Covered = n
		case channels.StatusFlooded:
			out.Counts.Flooded = n
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	if limit <= 0 {
		return out, nil
	}
	rows, err = s.db.Query(`SELECT * FROM (
		SELECT 'issue' AS source, d.id, d.issue_id, coalesce(p.title, ''), d.kind, d.status, d.attempts, d.created_ms, d.next_ms, d.done_ms, d.last_error
		FROM deliveries d LEFT JOIN issues p ON p.id = d.issue_id WHERE d.channel = ?
		UNION ALL
		SELECT 'notice', n.id, 0, n.title, n.kind, n.status, n.attempts, n.created_ms, n.next_ms, n.done_ms, n.last_error
		FROM notices n WHERE n.channel = ?)
		ORDER BY created_ms DESC, id DESC LIMIT ?`, channel, channel, limit)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var d channels.ChannelDelivery
		var created, next, done int64
		if err := rows.Scan(&d.Source, &d.ID, &d.IssueID, &d.Title, &d.Kind, &d.Status, &d.Attempts, &created, &next, &done, &d.LastError); err != nil {
			return out, err
		}
		d.Created, d.Done = fromMS(created), fromMS(done)
		if d.Status == channels.StatusPending {
			d.NextAt = fromMS(next)
		}
		out.Deliveries = append(out.Deliveries, d)
	}
	return out, rows.Err()
}
