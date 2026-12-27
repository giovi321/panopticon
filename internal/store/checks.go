package store

import (
	"encoding/json"
	"math"
	"time"
)

// CheckResult is one result of a probe check.
type CheckResult struct {
	Node, Check string
	At          time.Time // second resolution, UTC
	OK          bool      // outcome before thresholds
	LatencyMS   float64   // set for failed results too
	Err         string    // short error text, "" when OK
	Quiet       bool      // a maintenance window or node hold covered the node
}

// CheckChange is one change of a check's state, or a pause or resume.
type CheckChange struct {
	Node, Check string    `json:"-"`
	At          time.Time `json:"t"`
	State       string    `json:"state"` // "unknown", "up", "down", "paused", "resumed"
	Err         string    `json:"err,omitempty"`
}

// CheckRollup is the results of one check in one hour.
type CheckRollup struct {
	Node, Check            string
	Hour                   time.Time // truncated to the hour, UTC
	Total, OK, Maint       int       // OK counts only non-quiet results
	LatMin, LatSum, LatMax float64
}

// CheckPause is an active pause of a check.
type CheckPause struct {
	Node, Check string    `json:"-"`
	Until       time.Time `json:"until"` // zero: until resumed
	Note        string    `json:"note"`
	SetBy       string    `json:"setBy"`
	Source      string    `json:"source"` // "web", "mcp", "triage"
	SetAt       time.Time `json:"setAt"`
}

// MarshalJSON writes a pause without an end with "until": "".
func (p CheckPause) MarshalJSON() ([]byte, error) {
	type plain CheckPause
	return json.Marshal(struct {
		plain
		Until string `json:"until"`
	}{plain(p), ts(p.Until)})
}

// AppendCheckResults writes results and state changes in one transaction and
// folds the results into the hourly rollups. A second result of the same check
// in the same second replaces the first; a change already stored is kept.
func (s *Store) AppendCheckResults(rs []CheckResult, cs []CheckChange) error {
	if len(rs) == 0 && len(cs) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	type bucket struct {
		node, check string
		hour        int64
	}
	touched := map[bucket]bool{}
	for _, r := range rs {
		t := r.At.Unix()
		if _, err := tx.Exec(`INSERT OR REPLACE INTO check_results (node, check_id, t, ok, latency_ms, err, quiet)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, r.Node, r.Check, t, r.OK, r.LatencyMS, r.Err, r.Quiet); err != nil {
			return err
		}
		touched[bucket{r.Node, r.Check, r.At.Truncate(time.Hour).Unix()}] = true
	}
	for _, c := range cs {
		if _, err := tx.Exec(`INSERT INTO check_changes (node, check_id, t, state, err) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT DO NOTHING`, c.Node, c.Check, c.At.Unix(), c.State, c.Err); err != nil {
			return err
		}
	}
	// Recomputed from the raw rows, not added up, so a replaced result is not
	// counted twice.
	for b := range touched {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO check_rollups (node, check_id, hour, total, ok, maint, lat_min, lat_sum, lat_max)
			SELECT ?1, ?2, ?3, count(*), sum(ok AND NOT quiet), sum(quiet), min(latency_ms), sum(latency_ms), max(latency_ms)
			FROM check_results WHERE node = ?1 AND check_id = ?2 AND t >= ?3 AND t < ?3 + 3600`,
			b.node, b.check, b.hour); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// span turns a time range into bounds in Unix seconds; a zero time leaves
// that side open.
func span(from, to time.Time) (int64, int64) {
	lo, hi := int64(math.MinInt64), int64(math.MaxInt64)
	if !from.IsZero() {
		lo = from.Unix()
	}
	if !to.IsZero() {
		hi = to.Unix()
	}
	return lo, hi
}

// rowLimit is limit as SQLite takes it: 0 and below mean no limit.
func rowLimit(limit int) int {
	if limit <= 0 {
		return -1
	}
	return limit
}

// CheckResults returns the results of a check from from (included) to to (not
// included), oldest first. A zero time leaves that side open. With a limit
// above 0 the newest limit results are returned.
func (s *Store) CheckResults(node, check string, from, to time.Time, limit int) ([]CheckResult, error) {
	lo, hi := span(from, to)
	return s.checkResults(`SELECT node, check_id, t, ok, latency_ms, err, quiet FROM
		(SELECT * FROM check_results WHERE node = ? AND check_id = ? AND t >= ? AND t < ? ORDER BY t DESC LIMIT ?)
		ORDER BY t`, node, check, lo, hi, rowLimit(limit))
}

// RecentCheckResults returns the newest n results of every check, oldest
// first, by node+"/"+check.
func (s *Store) RecentCheckResults(n int) (map[string][]CheckResult, error) {
	rs, err := s.checkResults(`SELECT node, check_id, t, ok, latency_ms, err, quiet FROM
		(SELECT *, row_number() OVER (PARTITION BY node, check_id ORDER BY t DESC) AS newest FROM check_results)
		WHERE newest <= ? ORDER BY node, check_id, t`, n)
	if err != nil {
		return nil, err
	}
	out := map[string][]CheckResult{}
	for _, r := range rs {
		key := r.Node + "/" + r.Check
		out[key] = append(out[key], r)
	}
	return out, nil
}

func (s *Store) checkResults(q string, args ...any) ([]CheckResult, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CheckResult
	for rows.Next() {
		var r CheckResult
		var t int64
		if err := rows.Scan(&r.Node, &r.Check, &t, &r.OK, &r.LatencyMS, &r.Err, &r.Quiet); err != nil {
			return nil, err
		}
		r.At = time.Unix(t, 0).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

// CheckRollups returns the rollups of a check whose hour starts from from
// (included) to to (not included), oldest first. A zero time leaves that side
// open.
func (s *Store) CheckRollups(node, check string, from, to time.Time) ([]CheckRollup, error) {
	lo, hi := span(from, to)
	rows, err := s.db.Query(`SELECT hour, total, ok, maint, lat_min, lat_sum, lat_max FROM check_rollups
		WHERE node = ? AND check_id = ? AND hour >= ? AND hour < ? ORDER BY hour`, node, check, lo, hi)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CheckRollup
	for rows.Next() {
		r := CheckRollup{Node: node, Check: check}
		var hour int64
		if err := rows.Scan(&hour, &r.Total, &r.OK, &r.Maint, &r.LatMin, &r.LatSum, &r.LatMax); err != nil {
			return nil, err
		}
		r.Hour = time.Unix(hour, 0).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

// CheckChanges returns the state changes of a check before before (zero: all),
// newest first, at most limit of them (0 and below: all).
func (s *Store) CheckChanges(node, check string, before time.Time, limit int) ([]CheckChange, error) {
	_, hi := span(time.Time{}, before)
	rows, err := s.db.Query(`SELECT t, state, err FROM check_changes
		WHERE node = ? AND check_id = ? AND t < ? ORDER BY t DESC, state LIMIT ?`, node, check, hi, rowLimit(limit))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CheckChange
	for rows.Next() {
		c := CheckChange{Node: node, Check: check}
		var t int64
		if err := rows.Scan(&t, &c.State, &c.Err); err != nil {
			return nil, err
		}
		c.At = time.Unix(t, 0).UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}

// PutCheckPause stores a pause, replacing the one the check has.
func (s *Store) PutCheckPause(p CheckPause) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO check_pauses (node, check_id, until, note, set_by, set_at, source)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, p.Node, p.Check, ts(p.Until), p.Note, p.SetBy, ts(p.SetAt), p.Source)
	return err
}

// DeleteCheckPause removes the pause of a check and says whether it had one.
func (s *Store) DeleteCheckPause(node, check string) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM check_pauses WHERE node = ? AND check_id = ?`, node, check)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// CheckPauses lists the pauses, by node and check.
func (s *Store) CheckPauses() ([]CheckPause, error) {
	rows, err := s.db.Query(`SELECT node, check_id, until, note, set_by, set_at, source FROM check_pauses ORDER BY node, check_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CheckPause
	for rows.Next() {
		var p CheckPause
		var until, setAt string
		if err := rows.Scan(&p.Node, &p.Check, &until, &p.Note, &p.SetBy, &setAt, &p.Source); err != nil {
			return nil, err
		}
		p.Until, p.SetAt = parseTS(until), parseTS(setAt)
		out = append(out, p)
	}
	return out, rows.Err()
}

// PutCheckRollups writes hourly rollups as they are, replacing those of the
// same check and hour. It is for hours that have no raw results, as in the
// sample data: AppendCheckResults computes the others again from the raw rows.
func (s *Store) PutCheckRollups(rs []CheckRollup) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ins, err := tx.Prepare(`INSERT OR REPLACE INTO check_rollups (node, check_id, hour, total, ok, maint, lat_min, lat_sum, lat_max)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer ins.Close()
	for _, r := range rs {
		if _, err := ins.Exec(r.Node, r.Check, r.Hour.Unix(), r.Total, r.OK, r.Maint, r.LatMin, r.LatSum, r.LatMax); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteCheck removes the results, rollups and state changes of one check.
// Its pause stays.
func (s *Store) DeleteCheck(node, check string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"check_results", "check_rollups", "check_changes"} {
		if _, err := tx.Exec(`DELETE FROM `+table+` WHERE node = ? AND check_id = ?`, node, check); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PruneCheckResults deletes the raw results older than cutoff and returns how
// many. The rollups stay.
func (s *Store) PruneCheckResults(cutoff time.Time) (int64, error) {
	return pruneBatched(s.deleteLimited(`DELETE FROM check_results WHERE (node, check_id, t) IN
		(SELECT node, check_id, t FROM check_results WHERE t < ? LIMIT ?)`, cutoff.Unix()))
}

// PruneCheckHistory deletes the rollups and state changes older than cutoff
// and returns how many rows went. Pauses stay.
func (s *Store) PruneCheckHistory(cutoff time.Time) (int64, error) {
	rollups, err := pruneBatched(s.deleteLimited(`DELETE FROM check_rollups WHERE (node, check_id, hour) IN
		(SELECT node, check_id, hour FROM check_rollups WHERE hour < ? LIMIT ?)`, cutoff.Unix()))
	if err != nil {
		return rollups, err
	}
	changes, err := pruneBatched(s.deleteLimited(`DELETE FROM check_changes WHERE (node, check_id, t, state) IN
		(SELECT node, check_id, t, state FROM check_changes WHERE t < ? LIMIT ?)`, cutoff.Unix()))
	return rollups + changes, err
}
