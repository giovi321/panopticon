package store

import (
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// The flood guard (decisions 371 to 378) reads its count from the deliveries
// and notices tables, so a restart loses nothing. Flooded rows wait with
// next_ms at the end of their clock hour (index deliveries_waiting of
// migration 0038).

// floodNotHeld are the delivery kinds the flood guard neither counts nor
// holds: what a person did, as channels.MaintenanceHolds says.
const floodNotHeld = `'` + engine.EvDecision + `', '` + engine.EvComment + `', '` + engine.EvTriageRequested + `'`

// ownPage is the condition, on a delivery d, that its issue had a page of a
// judged kind (raised, worse, reminder, unfolded) sent on d's channel: paged
// on its own, not only listed in a burst page or a summary (decision 379).
const ownPage = `EXISTS (SELECT 1 FROM deliveries x WHERE x.channel = d.channel AND x.issue_id = d.issue_id AND x.status = 'sent'
		  AND x.kind IN ('` + engine.EvRaised + `', '` + engine.EvWorse + `', '` + engine.EvReminder + `', '` + engine.EvUnfolded + `'))`

// FloodCount counts the owner's releases too (decision 380), and leaves out
// the recovery of an issue paged on its own, which the guard never holds
// (decision 379).
func (s *Store) FloodCount(channel string, from, to time.Time) (int, error) {
	var pages, notices int
	err := s.db.QueryRow(`SELECT count(*) FROM deliveries d
		WHERE d.channel = ? AND d.status = 'sent' AND d.done_ms >= ? AND d.done_ms < ?
		  AND d.kind NOT IN (`+floodNotHeld+`)
		  AND NOT (d.kind = '`+engine.EvRecovered+`' AND `+ownPage+`)`, channel, ms(from), ms(to)).Scan(&pages)
	if err != nil {
		return 0, err
	}
	err = s.db.QueryRow(`SELECT count(*) FROM notices WHERE channel = ? AND kind = ? AND created_ms >= ? AND created_ms < ?`,
		channel, channels.KindBurstSummary, ms(from), ms(to)).Scan(&notices)
	if err != nil {
		return 0, err
	}
	return pages + notices, nil
}

func (s *Store) PagedAlone(channel string, issueID int64) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM (SELECT ? AS channel, ? AS issue_id) d WHERE `+ownPage, channel, issueID).Scan(&n)
	return n > 0, err
}

func (s *Store) FloodRow(id int64, until, now time.Time) (bool, error) {
	res, err := s.db.Exec(`UPDATE deliveries SET status = 'flooded', next_ms = ?, done_ms = 0 WHERE id = ? AND status IN ('pending', 'capped')`,
		ms(until), id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *Store) DueFloods(now time.Time) ([]channels.FloodGroup, error) {
	rows, err := s.db.Query(`SELECT d.channel, d.next_ms, d.id, d.issue_id, coalesce(v.number, 0), p.title, p.state, p.severity, p.node
		FROM deliveries d JOIN issues p ON p.id = d.issue_id LEFT JOIN vault_notes v ON v.issue_id = p.id
		WHERE d.status = 'flooded' AND d.next_ms <= ?
		ORDER BY d.channel, d.next_ms, d.id`, ms(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []channels.FloodGroup
	for rows.Next() {
		var ch string
		var end int64
		var number int
		var l channels.FloodLine
		if err := rows.Scan(&ch, &end, &l.DeliveryID, &l.IssueID, &number, &l.Title, &l.State, &l.Severity, &l.Node); err != nil {
			return nil, err
		}
		l.Ref = engine.RefOf(l.IssueID, number)
		if k := len(out) - 1; k >= 0 && out[k].Channel == ch && out[k].HourEnd.Equal(fromMS(end)) {
			out[k].Rows = append(out[k].Rows, l)
			continue
		}
		out = append(out, channels.FloodGroup{Channel: ch, HourEnd: fromMS(end), Rows: []channels.FloodLine{l}})
	}
	return out, rows.Err()
}

func (s *Store) FlushFlood(ids []int64, n channels.NewNotice, now time.Time) error {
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
		if _, err := tx.Exec(`UPDATE deliveries SET status = 'covered', covered_notice = ?, done_ms = ? WHERE status = 'flooded' AND id IN (`+in+`)`,
			append([]any{nid, ms(now)}, args...)...); err != nil {
			return err
		}
	}
	return tx.Commit()
}
