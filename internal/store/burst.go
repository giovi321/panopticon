package store

import (
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// The burst cap (migration 0038) reads its counts from the deliveries table:
// sent rows and their done_ms, so a restart loses nothing. The owner's
// releases (a gate decision of source released: "Page me" or a missed
// verdict) are neither counted nor listed.

// kindList is a placeholder list and its arguments for kinds; an empty list
// matches nothing.
func kindList(kinds []string) (string, []any) {
	if len(kinds) == 0 {
		return "NULL", nil
	}
	ph := make([]byte, 0, 2*len(kinds))
	args := make([]any, len(kinds))
	for i, k := range kinds {
		if i > 0 {
			ph = append(ph, ',')
		}
		ph = append(ph, '?')
		args[i] = k
	}
	return string(ph), args
}

// notReleased leaves out rows whose gate decision is an owner's release.
const notReleased = ` AND NOT EXISTS (SELECT 1 FROM gate_decisions g WHERE g.id = d.gate_decision_id AND g.source = '` + channels.GateSourceReleased + `')`

func (s *Store) BurstSent(channel string, ruleID int64, node string, kinds []string, since time.Time) (int, time.Time, error) {
	in, kargs := kindList(kinds)
	args := append([]any{channel, since.UnixMilli(), ruleID, node}, kargs...)
	var n int
	var oldest int64
	err := s.db.QueryRow(`SELECT count(DISTINCT d.issue_id), coalesce(min(d.done_ms), 0) FROM deliveries d JOIN issues p ON p.id = d.issue_id
		WHERE d.channel = ? AND d.status = 'sent' AND d.done_ms > ? AND p.rule_id = ? AND p.node = ?
		  AND d.kind IN (`+in+`)`+notReleased, args...).Scan(&n, &oldest)
	if err != nil {
		return 0, time.Time{}, err
	}
	return n, fromMS(oldest), nil
}

// burstCols are the columns of a BurstLine, after the delivery id.
const burstCols = `d.issue_id, coalesce(v.number, 0), p.title, p.state`

const burstFrom = ` FROM deliveries d JOIN issues p ON p.id = d.issue_id LEFT JOIN vault_notes v ON v.issue_id = p.id `

func scanBurstLine(sc interface{ Scan(...any) error }, extra ...any) (channels.BurstLine, error) {
	var l channels.BurstLine
	var number int
	if err := sc.Scan(append(extra, &l.DeliveryID, &l.IssueID, &number, &l.Title, &l.State)...); err != nil {
		return l, err
	}
	l.Ref = engine.RefOf(l.IssueID, number)
	return l, nil
}

func (s *Store) BurstSiblings(channel string, ruleID int64, node string, kinds []string, exclude int64, limit int) ([]channels.BurstLine, int, error) {
	in, kargs := kindList(kinds)
	args := append([]any{channel, ruleID, node}, kargs...)
	args = append(args, exclude, exclude)
	args = append(args, kargs...)
	// An issue already paged on the channel is no sibling: its worse or
	// reminder goes out on its own.
	rows, err := s.db.Query(`SELECT d.id, `+burstCols+burstFrom+`
		WHERE d.channel = ? AND d.status = 'pending' AND p.rule_id = ? AND p.node = ? AND d.kind IN (`+in+`)
		  AND d.id <> ? AND d.issue_id <> coalesce((SELECT issue_id FROM deliveries WHERE id = ?), 0)`+notReleased+`
		  AND NOT EXISTS (SELECT 1 FROM deliveries x WHERE x.channel = d.channel AND x.issue_id = d.issue_id
		                  AND x.status = 'sent' AND x.kind IN (`+in+`))
		ORDER BY d.id`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []channels.BurstLine
	total := 0
	for rows.Next() {
		l, err := scanBurstLine(rows)
		if err != nil {
			return nil, 0, err
		}
		total++
		if limit <= 0 || len(out) < limit {
			out = append(out, l)
		}
	}
	return out, total, rows.Err()
}

// finalStatus reports whether a delivery status is final: it sets done_ms.
func finalStatus(st string) bool {
	switch st {
	case channels.StatusPending, channels.StatusGated, channels.StatusHeld, channels.StatusCapped, channels.StatusFlooded:
		return false
	}
	return true
}

func (s *Store) SetDeliveryStatus(id int64, from, to string, coveredBy int64, now time.Time) (bool, error) {
	done := int64(0)
	if finalStatus(to) {
		done = ms(now)
	}
	res, err := s.db.Exec(`UPDATE deliveries SET status = ?, covered_by = ?, done_ms = ? WHERE id = ? AND status = ?`,
		to, coveredBy, done, id, from)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *Store) CoverDeliveries(ids []int64, by int64, now time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	in, args := idList(ids)
	_, err := s.db.Exec(`UPDATE deliveries SET status = 'covered', covered_by = ?, done_ms = ? WHERE status = 'pending' AND id IN (`+in+`)`,
		append([]any{by, ms(now)}, args...)...)
	return err
}

// IssuePagedOn counts a delivery listed in a flood summary as paged: the
// flood guard held it, but the owner was told about the issue in the hour's
// summary, so its recovery is no silent recovery of a listed issue.
func (s *Store) IssuePagedOn(channel string, issueID int64, kinds []string) (bool, bool, error) {
	in, kargs := kindList(kinds)
	args := append([]any{channel, issueID}, kargs...)
	var paged, covered int
	err := s.db.QueryRow(`SELECT coalesce(max(d.status = 'sent' OR (d.status = 'covered' AND n.kind = '`+channels.KindFloodSummary+`')), 0),
		  coalesce(max(d.status IN ('covered', 'capped')), 0)
		FROM deliveries d LEFT JOIN notices n ON n.id = d.covered_notice AND d.covered_notice <> 0
		WHERE d.channel = ? AND d.issue_id = ? AND d.kind IN (`+in+`)`, args...).Scan(&paged, &covered)
	if err != nil {
		return false, false, err
	}
	return paged != 0, covered != 0, nil
}

func (s *Store) DueBursts() ([]channels.BurstGroup, error) {
	rows, err := s.db.Query(`SELECT d.channel, p.rule_id, coalesce(r.name, ''), p.node, d.id, ` + burstCols + burstFrom + `
		LEFT JOIN rules r ON r.id = p.rule_id
		WHERE d.status = 'capped'
		ORDER BY d.channel, p.rule_id, p.node, d.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []channels.BurstGroup
	for rows.Next() {
		var ch, rule, node string
		var ruleID int64
		l, err := scanBurstLine(rows, &ch, &ruleID, &rule, &node)
		if err != nil {
			return nil, err
		}
		if k := len(out) - 1; k >= 0 && out[k].Channel == ch && out[k].RuleID == ruleID && out[k].Node == node {
			out[k].Rows = append(out[k].Rows, l)
			continue
		}
		out = append(out, channels.BurstGroup{Channel: ch, RuleID: ruleID, Rule: rule, Node: node, Rows: []channels.BurstLine{l}})
	}
	return out, rows.Err()
}

func (s *Store) FlushBurst(ids []int64, n channels.NewNotice, now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO notices (channel, kind, title, body, ref, issue_id, data, created_ms, next_ms) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT DO NOTHING`, n.Channel, n.Kind, n.Title, n.Body, n.Ref, n.IssueID, n.Data, ms(now), ms(now))
	if err != nil {
		return err
	}
	nid, _ := res.LastInsertId()
	if a, _ := res.RowsAffected(); a == 0 {
		// Flushed already under the same ref: the rows belong to that notice.
		if err := tx.QueryRow(`SELECT id FROM notices WHERE channel = ? AND kind = ? AND ref = ?`, n.Channel, n.Kind, n.Ref).Scan(&nid); err != nil {
			return err
		}
	}
	if len(ids) > 0 {
		in, args := idList(ids)
		if _, err := tx.Exec(`UPDATE deliveries SET status = 'covered', covered_notice = ?, done_ms = ? WHERE status = 'capped' AND id IN (`+in+`)`,
			append([]any{nid, ms(now)}, args...)...); err != nil {
			return err
		}
	}
	return tx.Commit()
}
