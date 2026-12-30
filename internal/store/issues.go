package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

// DeleteNode removes a node, its items and every link that names it.
func (s *Store) DeleteNode(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM items WHERE node = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM links WHERE from_node = ? OR to_node = ?`, id, id); err != nil {
		return err
	}
	// The node's own bindings go with it; bindings of other nodes to it
	// stay and read as a disappeared entity.
	if _, err := tx.Exec(`DELETE FROM node_bindings WHERE node_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM storage_layouts WHERE node = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM agent_configs WHERE node = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM nodes WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

const ruleCols = `id, name, type, sel_node, sel_key, sel_kinds, sel_tags, raise_cond, raise_for, clear_cond, clear_for, worse_cond, worse_for, stale_after, severity, enabled, routes, track, digest, triage, muted_until_ms, muted_by, mute_set_ms, informational, gate`

func scanRule(sc interface{ Scan(...any) error }) (engine.Rule, error) {
	var r engine.Rule
	var en int
	var routes, kinds, tags string
	var mutedMS, muteSet int64
	var info int
	err := sc.Scan(&r.ID, &r.Name, &r.Type, &r.Selector.Node, &r.Selector.Key, &kinds, &tags,
		&r.Raise, &r.RaiseFor, &r.Clear, &r.ClearFor, &r.Worse, &r.WorseFor, &r.StaleAfter, &r.Severity, &en, &routes, &r.Track, &r.Digest, &r.Triage, &mutedMS, &r.MutedBy, &muteSet, &info, &r.Gate)
	r.Enabled = en != 0
	r.Informational = info != 0
	if mutedMS != 0 {
		t := fromMS(mutedMS)
		r.MutedUntil = &t
	}
	r.MuteSet = fromMS(muteSet)
	if err == nil {
		if r.Selector.Kinds, err = listFromJSON(kinds); err != nil {
			return r, fmt.Errorf("rule %d kinds: %w", r.ID, err)
		}
		if r.Selector.Tags, err = listFromJSON(tags); err != nil {
			return r, fmt.Errorf("rule %d tags: %w", r.ID, err)
		}
	}
	if err == nil && routes != "" {
		if jerr := json.Unmarshal([]byte(routes), &r.Routes); jerr != nil {
			return r, fmt.Errorf("rule %d routes: %w", r.ID, jerr)
		}
	}
	return r, err
}

// listFromJSON reads a stored selector list; it never returns nil.
func listFromJSON(s string) ([]string, error) {
	out := []string{}
	if s == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

func listJSON(l []string) string {
	if len(l) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(l)
	return string(b)
}

func (s *Store) ListRules() ([]engine.Rule, error) {
	rows, err := s.db.Query(`SELECT ` + ruleCols + ` FROM rules ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []engine.Rule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		r.Overrides = []engine.Override{}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if err := s.attachOverrides(out); err != nil {
		return nil, err
	}
	return out, nil
}

type execer interface {
	Exec(string, ...any) (sql.Result, error)
}

func insertRule(x execer, r engine.Rule) (engine.Rule, error) {
	res, err := x.Exec(`INSERT INTO rules (name, type, sel_node, sel_key, sel_kinds, sel_tags, raise_cond, raise_for, clear_cond, clear_for, worse_cond, worse_for, stale_after, severity, enabled, routes, track, digest, triage, muted_until_ms, muted_by, mute_set_ms, informational, gate)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Name, r.Type, r.Selector.Node, r.Selector.Key, listJSON(r.Selector.Kinds), listJSON(r.Selector.Tags), r.Raise, r.RaiseFor, r.Clear, r.ClearFor,
		r.Worse, r.WorseFor, r.StaleAfter, r.Severity, b2i(r.Enabled), routesJSON(r.Routes), trackOf(r), r.Digest, triageOf(r), mutedMS(r), r.MutedBy, ms(r.MuteSet), b2i(r.Informational), gateOf(r))
	if err != nil {
		return r, err
	}
	r.ID, err = res.LastInsertId()
	return r, err
}

func mutedMS(r engine.Rule) int64 {
	if r.MutedUntil == nil {
		return 0
	}
	return ms(*r.MutedUntil)
}

// RuleIssues lists the open and snoozed issues of a rule.
func (s *Store) RuleIssues(ruleID int64) ([]engine.Issue, error) {
	return s.queryIssues(`WHERE rule_id = ? AND state IN ('open', 'snoozed') ORDER BY id`, ruleID)
}

// ClearMuteNotice marks the end of a rule's mute as told, unless the rule
// was muted again in the meantime.
func (s *Store) ClearMuteNotice(ruleID int64, now time.Time) error {
	_, err := s.db.Exec(`UPDATE rules SET mute_set_ms = 0 WHERE id = ? AND muted_until_ms <= ?`, ruleID, ms(now))
	return err
}

func (s *Store) InsertRule(r engine.Rule) (engine.Rule, error) { return insertRule(s.db, r) }

func (s *Store) UpdateRule(r engine.Rule) error {
	res, err := s.db.Exec(`UPDATE rules SET name=?, type=?, sel_node=?, sel_key=?, sel_kinds=?, sel_tags=?, raise_cond=?, raise_for=?, clear_cond=?, clear_for=?,
		worse_cond=?, worse_for=?, stale_after=?, severity=?, enabled=?, routes=?, track=?, digest=?, triage=?, muted_until_ms=?, muted_by=?, mute_set_ms=?, informational=?, gate=? WHERE id=?`,
		r.Name, r.Type, r.Selector.Node, r.Selector.Key, listJSON(r.Selector.Kinds), listJSON(r.Selector.Tags), r.Raise, r.RaiseFor, r.Clear, r.ClearFor,
		r.Worse, r.WorseFor, r.StaleAfter, r.Severity, b2i(r.Enabled), routesJSON(r.Routes), trackOf(r), r.Digest, triageOf(r), mutedMS(r), r.MutedBy, ms(r.MuteSet), b2i(r.Informational), gateOf(r), r.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return engine.ErrNotFound
	}
	return nil
}

// DeleteRule removes a rule and its placement in the rules folders.
func (s *Store) DeleteRule(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM rules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return engine.ErrNotFound
	}
	if _, err := tx.Exec(`DELETE FROM folder_items WHERE screen = 'rules' AND item_ref = ?`,
		strconv.FormatInt(id, 10)); err != nil {
		return err
	}
	return tx.Commit()
}

const seededKey = "rules_seeded"

// SeedRules inserts rs once. Seeding is recorded in meta, so a default rule
// the owner deleted is not recreated.
func (s *Store) SeedRules(rs []engine.Rule) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM meta WHERE key = ?`, seededKey).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	var have int
	if err := tx.QueryRow(`SELECT count(*) FROM rules`).Scan(&have); err != nil {
		return err
	}
	if have == 0 {
		for _, r := range rs {
			n, err := r.Normalize()
			if err != nil {
				return fmt.Errorf("default rule %q: %w", r.Name, err)
			}
			if _, err := insertRule(tx, n); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(`INSERT INTO meta (key, value) VALUES (?, ?)`, seededKey, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	return tx.Commit()
}

const probCols = `id, fingerprint, rule_id, node, item_key, root, title, state, severity, opened, resolved, snoozed_until, reminded, acknowledged_at, coalesce((SELECT informational FROM rules WHERE rules.id = issues.rule_id), 0), coalesce(vault_notes.number, 0), coalesce(vault_notes.file, '')`

// probFrom joins the issue's vault note (issue_id is its primary key, so at
// most one row per issue).
const probFrom = ` FROM issues LEFT JOIN vault_notes ON vault_notes.issue_id = issues.id `

func scanIssue(sc interface{ Scan(...any) error }) (engine.Issue, error) {
	var p engine.Issue
	var opened, resolved, snoozed, reminded, acked string
	var info int
	err := sc.Scan(&p.ID, &p.Fingerprint, &p.RuleID, &p.Node, &p.ItemKey, &p.Root, &p.Title, &p.State, &p.Severity,
		&opened, &resolved, &snoozed, &reminded, &acked, &info, &p.Number, &p.Note)
	p.Informational = info != 0
	p.Opened, p.Resolved, p.SnoozedUntil, p.Reminded = parseTS(opened), parseTS(resolved), parseTS(snoozed), parseTS(reminded)
	p.AcknowledgedAt = parseTS(acked)
	p.Children = []string{}
	p.Events = []engine.Event{}
	p.Triage = "idle"
	p.Ref, p.Local = engine.RefOf(p.ID, p.Number), engine.LocalRef(p.ID)
	return p, err
}

func (s *Store) queryIssues(where string, args ...any) ([]engine.Issue, error) {
	rows, err := s.db.Query(`SELECT `+probCols+probFrom+where, args...)
	if err != nil {
		return nil, err
	}
	var out []engine.Issue
	for rows.Next() {
		p, err := scanIssue(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, p)
	}
	rows.Close()
	return out, rows.Err()
}

func (s *Store) withEvents(ps []engine.Issue) ([]engine.Issue, error) {
	for i := range ps {
		evs, err := s.events(ps[i].ID)
		if err != nil {
			return nil, err
		}
		ps[i].Events = evs
		ps[i].Triage = engine.TriageStateOf(evs)
	}
	if err := s.withChildren(ps); err != nil {
		return nil, err
	}
	if ps == nil {
		ps = []engine.Issue{}
	}
	return ps, nil
}

func (s *Store) events(issueID int64) ([]engine.Event, error) {
	rows, err := s.db.Query(`SELECT at, kind, actor, body FROM events WHERE issue_id = ? ORDER BY id`, issueID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []engine.Event{}
	for rows.Next() {
		var e engine.Event
		var at string
		if err := rows.Scan(&at, &e.Kind, &e.Who, &e.Text); err != nil {
			return nil, err
		}
		e.At = parseTS(at)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ActiveIssues returns open, snoozed and ignored issues with their
// children but without events.
func (s *Store) ActiveIssues() ([]engine.Issue, error) {
	ps, err := s.queryIssues(`WHERE state <> 'resolved' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	return ps, s.withChildren(ps)
}

// Issues lists newest first. Resolved issues are capped at the latest 500.
func (s *Store) Issues(all bool) ([]engine.Issue, error) {
	var ps []engine.Issue
	var err error
	if all {
		ps, err = s.queryIssues(`ORDER BY id DESC LIMIT 500`)
	} else {
		ps, err = s.queryIssues(`WHERE state IN ('open', 'snoozed') ORDER BY id DESC`)
	}
	if err != nil {
		return nil, err
	}
	return s.withEvents(ps)
}

func (s *Store) Issue(id int64) (engine.Issue, bool, error) {
	ps, err := s.queryIssues(`WHERE id = ?`, id)
	if err != nil || len(ps) == 0 {
		return engine.Issue{}, false, err
	}
	ps, err = s.withEvents(ps)
	if err != nil {
		return engine.Issue{}, false, err
	}
	return ps[0], true, nil
}

func (s *Store) InsertIssue(p engine.Issue, first engine.Event) (engine.Issue, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO issues (fingerprint, rule_id, node, item_key, root, title, state, severity, opened, resolved, snoozed_until, reminded, acknowledged_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Fingerprint, p.RuleID, p.Node, p.ItemKey, p.Root, p.Title, p.State, p.Severity, ts(p.Opened), ts(p.Resolved), ts(p.SnoozedUntil), ts(p.Reminded), ts(p.AcknowledgedAt))
	if err != nil {
		return p, err
	}
	if p.ID, err = res.LastInsertId(); err != nil {
		return p, err
	}
	if _, err := tx.Exec(`INSERT INTO events (issue_id, at, kind, actor, body) VALUES (?, ?, ?, ?, ?)`,
		p.ID, ts(first.At), first.Kind, first.Who, first.Text); err != nil {
		return p, err
	}
	p.Ref, p.Local = engine.LocalRef(p.ID), engine.LocalRef(p.ID)
	p.Events = []engine.Event{first}
	return p, tx.Commit()
}

func (s *Store) UpdateIssue(p engine.Issue) error {
	_, err := s.db.Exec(`UPDATE issues SET title=?, state=?, severity=?, resolved=?, snoozed_until=?, reminded=?, acknowledged_at=? WHERE id=?`,
		p.Title, p.State, p.Severity, ts(p.Resolved), ts(p.SnoozedUntil), ts(p.Reminded), ts(p.AcknowledgedAt), p.ID)
	return err
}

// DeleteIssuesByFingerprintPrefix removes issues whose fingerprint
// starts with prefix, with their events, folds and deliveries. -demo uses it
// to replace its sample issues at each start.
func (s *Store) DeleteIssuesByFingerprintPrefix(prefix string) error {
	if prefix == "" {
		return fmt.Errorf("empty fingerprint prefix")
	}
	_, err := s.db.Exec(`DELETE FROM issues WHERE substr(fingerprint, 1, ?) = ?`, len(prefix), prefix)
	return err
}

func (s *Store) AddEvent(issueID int64, e engine.Event) error {
	_, err := s.db.Exec(`INSERT INTO events (issue_id, at, kind, actor, body) VALUES (?, ?, ?, ?, ?)`,
		issueID, ts(e.At), e.Kind, e.Who, e.Text)
	return err
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func routesJSON(r engine.Routes) string {
	if len(r) == 0 {
		return ""
	}
	b, _ := json.Marshal(r)
	return string(b)
}

func trackOf(r engine.Rule) string {
	if r.Track == "" {
		return engine.TrackLasting
	}
	return r.Track
}

func gateOf(r engine.Rule) string {
	if r.Gate == "" {
		return engine.GateAI
	}
	return r.Gate
}

func triageOf(r engine.Rule) string {
	if r.Triage == "" {
		return engine.TriageOnRequest
	}
	return r.Triage
}
