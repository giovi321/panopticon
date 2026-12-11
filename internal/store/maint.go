package store

import (
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/maint"
	"time"
)

const windowCols = `id, scope, from_ms, until_ms, ended_ms, reason, created_by, source, created_ms, started, summarized`

// Windows lists every maintenance window.
func (s *Store) Windows() ([]maint.Window, error) {
	rows, err := s.db.Query(`SELECT ` + windowCols + ` FROM maintenance ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []maint.Window{}
	for rows.Next() {
		var w maint.Window
		var from, until, ended, created int64
		var started, summarized int
		if err := rows.Scan(&w.ID, &w.Scope, &from, &until, &ended, &w.Reason, &w.CreatedBy, &w.Source, &created,
			&started, &summarized); err != nil {
			return nil, err
		}
		w.From, w.Until, w.EndedAt, w.Created = fromMS(from), fromMS(until), fromMS(ended), fromMS(created)
		w.Started, w.Summarized = started != 0, summarized != 0
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) InsertWindow(w maint.Window) (maint.Window, error) {
	res, err := s.db.Exec(`INSERT INTO maintenance (scope, from_ms, until_ms, ended_ms, reason, created_by, source, created_ms, started, summarized)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, w.Scope, ms(w.From), ms(w.Until), ms(w.EndedAt), w.Reason, w.CreatedBy, w.Source,
		ms(w.Created), b2i(w.Started), b2i(w.Summarized))
	if err != nil {
		return w, err
	}
	w.ID, err = res.LastInsertId()
	return w, err
}

func (s *Store) UpdateWindow(w maint.Window) error {
	res, err := s.db.Exec(`UPDATE maintenance SET scope=?, from_ms=?, until_ms=?, ended_ms=?, reason=?, started=?, summarized=? WHERE id=?`,
		w.Scope, ms(w.From), ms(w.Until), ms(w.EndedAt), w.Reason, b2i(w.Started), b2i(w.Summarized), w.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return engine.ErrNotFound
	}
	return nil
}

// IssuesTouching lists the issues that were open at some time in
// [from, to), with their children. Times are stored as RFC 3339 text, so
// they are compared after parsing.
func (s *Store) IssuesTouching(from, to time.Time) ([]engine.Issue, error) {
	ps, err := s.queryIssues(`ORDER BY id`)
	if err != nil {
		return nil, err
	}
	var out []engine.Issue
	for _, p := range ps {
		if !p.Opened.Before(to) {
			continue
		}
		if !p.Resolved.IsZero() && p.Resolved.Before(from) {
			continue
		}
		out = append(out, p)
	}
	return out, s.withChildren(out)
}

var _ maint.Repo = (*Store)(nil)
