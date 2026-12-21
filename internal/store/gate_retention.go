package store

import (
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
)

// telegramActionsKeep is how long a Telegram button row stays after it
// expired.
const telegramActionsKeep = 30 * 24 * time.Hour

// pruneGate deletes the gate decisions created before cutoff, and the
// verdicts on them. A decision stays when a delivery is still held on it (or
// gated, without a decision yet) and when another decision that stays names
// it as the one it supersedes: a release keeps the hold it replaced. A hold
// and its release that are both old go together: each pass deletes the
// decisions nothing keeps, so the release goes first and the hold on the
// next pass.
func (s *Store) pruneGate(cutoff time.Time) (int64, error) {
	var total int64
	for {
		n, err := pruneBatched(s.deleteLimited(`DELETE FROM gate_decisions WHERE id IN
			(SELECT d.id FROM gate_decisions d WHERE d.created_ms < ?
			  AND NOT EXISTS (SELECT 1 FROM deliveries x WHERE x.gate_decision_id = d.id AND x.status IN ('held', 'gated'))
			  AND NOT EXISTS (SELECT 1 FROM gate_decisions k WHERE k.supersedes = d.id)
			 LIMIT ?)`, ms(cutoff)))
		total += n
		if err != nil {
			return total, err
		}
		if n == 0 {
			break
		}
	}
	// The feedback table cascades from the decision, which holds when foreign
	// keys are on; this keeps the rows of a database opened without them.
	if _, err := s.db.Exec(`DELETE FROM gate_feedback WHERE decision_id NOT IN (SELECT id FROM gate_decisions)`); err != nil {
		return total, err
	}
	return total, nil
}

// GateFeedbackFor lists the verdicts on several decisions with one query:
// by decision id, each list oldest first. A decision without a verdict has no
// entry.
func (s *Store) GateFeedbackFor(ids []int64) (map[int64][]channels.GateFeedback, error) {
	out := map[int64][]channels.GateFeedback{}
	const chunk = 500
	for len(ids) > 0 {
		n := min(chunk, len(ids))
		part := ids[:n]
		ids = ids[n:]
		args := make([]any, len(part))
		for i, id := range part {
			args[i] = id
		}
		rows, err := s.db.Query(`SELECT `+gateFeedbackCols+` FROM gate_feedback f WHERE f.decision_id IN (?`+strings.Repeat(",?", len(part)-1)+`) ORDER BY f.id`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			f, err := scanGateFeedback(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			out[f.DecisionID] = append(out[f.DecisionID], f)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
