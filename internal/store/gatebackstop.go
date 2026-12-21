package store

import (
	"time"

	"github.com/giovi321/panopticon/internal/channels"
)

// GateFeedbackSince lists the verdicts given at or after t, oldest first:
// what the gate summary counts.
func (s *Store) GateFeedbackSince(t time.Time) ([]channels.GateFeedback, error) {
	rows, err := s.db.Query(`SELECT `+gateFeedbackCols+` FROM gate_feedback f WHERE f.created_ms >= ? ORDER BY f.id`, ms(t))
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

// TaskSpend is a task's spend in USD over every target on the UTC days from
// from up to, not including, to ("2006-01-02").
func (s *Store) TaskSpend(task, from, to string) (float64, error) {
	var usd float64
	err := s.db.QueryRow(`SELECT coalesce(sum(usd), 0) FROM ai_spend WHERE task = ? AND day >= ? AND day < ?`, task, from, to).Scan(&usd)
	return usd, err
}
