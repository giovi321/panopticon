package store

import (
	"database/sql"
	"time"
)

// HistoryRow is one recorded value of an item. Num nil means the item had no
// numeric value at that time.
type HistoryRow struct {
	Item string
	At   time.Time
	Num  *float64
}

// HistoryPoint is a recorded value read back.
type HistoryPoint struct {
	At  time.Time
	Num *float64
}

// AppendHistory writes rows in one transaction. A second row of the same
// item in the same second replaces the first.
func (s *Store) AppendHistory(rows []HistoryRow) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ensure, err := tx.Prepare(`INSERT INTO history_series (item) VALUES (?) ON CONFLICT(item) DO NOTHING`)
	if err != nil {
		return err
	}
	defer ensure.Close()
	ins, err := tx.Prepare(`INSERT OR REPLACE INTO history (series, t, v)
		VALUES ((SELECT id FROM history_series WHERE item = ?), ?, ?)`)
	if err != nil {
		return err
	}
	defer ins.Close()
	for _, r := range rows {
		if _, err := ensure.Exec(r.Item); err != nil {
			return err
		}
		var v any
		if r.Num != nil {
			v = *r.Num
		}
		if _, err := ins.Exec(r.Item, r.At.Unix(), v); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// History returns the recorded values of an item from from to to, oldest
// first. The last value before from comes first, so the value at from is
// known.
func (s *Store) History(item string, from, to time.Time) ([]HistoryPoint, error) {
	var id int64
	err := s.db.QueryRow(`SELECT id FROM history_series WHERE item = ?`, item).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []HistoryPoint
	var t int64
	var v sql.NullFloat64
	err = s.db.QueryRow(`SELECT t, v FROM history WHERE series = ? AND t < ? ORDER BY t DESC LIMIT 1`, id, from.Unix()).Scan(&t, &v)
	switch {
	case err == nil:
		out = append(out, HistoryPoint{At: time.Unix(t, 0).UTC(), Num: fromNull(v)})
	case err != sql.ErrNoRows:
		return nil, err
	}
	rows, err := s.db.Query(`SELECT t, v FROM history WHERE series = ? AND t >= ? AND t <= ? ORDER BY t`, id, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		if err := rows.Scan(&t, &v); err != nil {
			return nil, err
		}
		out = append(out, HistoryPoint{At: time.Unix(t, 0).UTC(), Num: fromNull(v)})
	}
	return out, rows.Err()
}

// PruneHistory deletes the rows older than before, series by series so each
// delete walks the primary key, and drops series left without rows. It
// returns the number of rows deleted.
func (s *Store) PruneHistory(before time.Time) (int64, error) {
	rows, err := s.db.Query(`SELECT id FROM history_series`)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var total int64
	for _, id := range ids {
		res, err := s.db.Exec(`DELETE FROM history WHERE series = ? AND t < ?`, id, before.Unix())
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
	}
	_, err = s.db.Exec(`DELETE FROM history_series WHERE NOT EXISTS (SELECT 1 FROM history WHERE series = history_series.id)`)
	return total, err
}

// HistoryCount returns the number of series and rows kept.
func (s *Store) HistoryCount() (series, rows int64, err error) {
	if err = s.db.QueryRow(`SELECT count(*) FROM history_series`).Scan(&series); err != nil {
		return
	}
	err = s.db.QueryRow(`SELECT count(*) FROM history`).Scan(&rows)
	return
}
