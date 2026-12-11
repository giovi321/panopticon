package store

import (
	"database/sql"
	"errors"
	"strconv"

	"github.com/giovi321/panopticon/internal/engine"
)

const triageCursorKey = "triage_cursor"

// TriageCursor returns the last event id the triage service handled. The
// first call sets it to the newest event, so requests and openings from
// before triage existed are not triaged.
func (s *Store) TriageCursor() (int64, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, triageCursorKey).Scan(&v)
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
	return maxID, s.SetTriageCursor(maxID)
}

func (s *Store) SetTriageCursor(id int64) error {
	_, err := s.db.Exec(`INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		triageCursorKey, strconv.FormatInt(id, 10))
	return err
}

// AddSpend adds one run and its cost to a target's day.
func (s *Store) AddSpend(day, target string, usd float64) error {
	_, err := s.db.Exec(`INSERT INTO triage_spend (day, target, usd, runs) VALUES (?, ?, ?, 1)
		ON CONFLICT (day, target) DO UPDATE SET usd = usd + excluded.usd, runs = runs + 1`, day, target, usd)
	return err
}

// Spend is a target's spend on a day in USD.
func (s *Store) Spend(day, target string) (float64, error) {
	var usd float64
	err := s.db.QueryRow(`SELECT usd FROM triage_spend WHERE day = ? AND target = ?`, day, target).Scan(&usd)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return usd, err
}

// ThinkingIssues lists issues whose latest triage event is a start: a
// run that a restart cut off.
func (s *Store) ThinkingIssues() ([]int64, error) {
	rows, err := s.db.Query(`SELECT issue_id, kind FROM events e
		WHERE kind IN (?, ?, ?) AND id = (SELECT max(id) FROM events WHERE issue_id = e.issue_id AND kind IN (?, ?, ?))`,
		engine.EvTriageStarted, engine.EvAgentNote, engine.EvTriageFailed,
		engine.EvTriageStarted, engine.EvAgentNote, engine.EvTriageFailed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		var kind string
		if err := rows.Scan(&id, &kind); err != nil {
			return nil, err
		}
		if kind == engine.EvTriageStarted {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}
