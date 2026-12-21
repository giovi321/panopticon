package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

func smartTS(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(auditTimeFormat)
}

// SmartTest is one self-test result of one disk, as the agent published it.
// Payload is the smartctl and arrays JSON; the retention run clears it on old
// rows. ReportLost marks a result whose report the agent could not read.
type SmartTest struct {
	ID            int64
	Node          string
	Component     string
	Serial        string
	Device        string
	Groups        []string
	Type          string
	RunID         string
	StartedAt     time.Time
	EndedAt       time.Time
	Result        string
	Detail        string
	LBAFirstError *int64
	PowerOnHours  int64
	Retries       int
	ReportLost    bool
	Payload       []byte
	ReceivedAt    time.Time
}

// SmartTestFilter narrows SmartTests; zero fields match everything. The
// newest test (by end time) comes first.
type SmartTestFilter struct {
	Node, Component, Type, Result string
	Since                         time.Time
	Limit                         int
}

// InsertSmartTest stores a result once. The key is (node, component, type,
// started): a result that is already stored, such as a retained one replayed
// after a restart, is not stored again; inserted is false and id is the row
// that holds it.
func (s *Store) InsertSmartTest(t SmartTest) (id int64, inserted bool, err error) {
	groups, _ := json.Marshal(append([]string{}, t.Groups...))
	recv := t.ReceivedAt
	if recv.IsZero() {
		recv = time.Now()
	}
	var payload any
	if len(t.Payload) > 0 {
		payload = string(t.Payload)
	}
	var lba any
	if t.LBAFirstError != nil {
		lba = *t.LBAFirstError
	}
	res, err := s.db.Exec(`INSERT INTO smart_tests (node, component, serial, device, groups, type, run_id, started_at, ended_at,
		result, detail, lba_first_error, power_on_hours, retries, report_lost, payload, received_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (node, component, type, started_at) DO NOTHING`,
		t.Node, t.Component, t.Serial, t.Device, string(groups), t.Type, t.RunID, smartTS(t.StartedAt), smartTS(t.EndedAt),
		t.Result, t.Detail, lba, t.PowerOnHours, t.Retries, t.ReportLost, payload, smartTS(recv))
	if err != nil {
		return 0, false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, false, err
	}
	if n > 0 {
		id, err = res.LastInsertId()
		return id, true, err
	}
	err = s.db.QueryRow(`SELECT id FROM smart_tests WHERE node = ? AND component = ? AND type = ? AND started_at = ?`,
		t.Node, t.Component, t.Type, smartTS(t.StartedAt)).Scan(&id)
	return id, false, err
}

const smartTestSelect = `SELECT id, node, component, serial, device, groups, type, run_id, started_at, ended_at, result, detail,
		lba_first_error, power_on_hours, retries, report_lost, payload, received_at FROM smart_tests`

// SmartTests lists stored tests, newest end time first.
func (s *Store) SmartTests(f SmartTestFilter) ([]SmartTest, error) {
	q := smartTestSelect
	var where []string
	var args []any
	add := func(col, v string) {
		if v != "" {
			where = append(where, col+" = ?")
			args = append(args, v)
		}
	}
	add("node", f.Node)
	add("component", f.Component)
	add("type", f.Type)
	add("result", f.Result)
	if !f.Since.IsZero() {
		where = append(where, "ended_at >= ?")
		args = append(args, smartTS(f.Since))
	}
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, ` AND `)
	}
	q += ` ORDER BY ended_at DESC, id DESC`
	if f.Limit > 0 {
		q += ` LIMIT ?`
		args = append(args, f.Limit)
	}
	return s.queryTests(q, args...)
}

func (s *Store) smartTestsWhere(where string, args ...any) ([]SmartTest, error) {
	return s.queryTests(smartTestSelect+` `+where, args...)
}

func (s *Store) queryTests(q string, args ...any) ([]SmartTest, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SmartTest
	for rows.Next() {
		var t SmartTest
		var groups, started, ended, recv string
		var lba, poh sql.NullInt64
		var payload sql.NullString
		if err := rows.Scan(&t.ID, &t.Node, &t.Component, &t.Serial, &t.Device, &groups, &t.Type, &t.RunID, &started, &ended,
			&t.Result, &t.Detail, &lba, &poh, &t.Retries, &t.ReportLost, &payload, &recv); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(groups), &t.Groups)
		t.StartedAt, t.EndedAt, t.ReceivedAt = parseTS(started), parseTS(ended), parseTS(recv)
		if lba.Valid {
			v := lba.Int64
			t.LBAFirstError = &v
		}
		t.PowerOnHours = poh.Int64
		if payload.Valid {
			t.Payload = []byte(payload.String)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SmartReview is a queued or finished review of a disk. State is pending,
// done, deferred or failed. A pending review is offered from NotBefore on.
type SmartReview struct {
	ID        int64
	TestID    *int64
	Node      string
	Component string
	Trigger   string // test, score_drop, manual
	Target    string
	State     string
	Verdict   string // healthy, watch, replace_soon, replace_now; "" while none
	// BaseVerdict is the verdict before any raise for an array partner; ""
	// for a review stored before base verdicts were kept.
	BaseVerdict string
	Confidence  string
	Summary     string
	Reasons     json.RawMessage
	ArrayRisk   string
	Actions     json.RawMessage
	RawText     string
	CostUSD     float64
	Tokens      int64
	Attempts    int
	NotBefore   time.Time
	CreatedAt   time.Time
	FinishedAt  time.Time
	// Score is the disk's health score when the review was done; nil until then.
	Score *int
}

// ReviewOutcome is what FinishReview writes to a review. State is the new
// state: done, failed, deferred, or pending to try again at NotBefore.
type ReviewOutcome struct {
	State   string
	Target  string
	Verdict string
	// BaseVerdict is the verdict before any raise for an array partner.
	BaseVerdict string
	Confidence  string
	Summary     string
	Reasons     json.RawMessage
	ArrayRisk   string
	Actions     json.RawMessage
	RawText     string
	CostUSD     float64
	Tokens      int64
	Attempts    int
	NotBefore   time.Time
	FinishedAt  time.Time
	// Score is the health score the review saw; set only on a done review.
	Score *int
}

// EnqueueReview queues a review as pending. A review for a test that already
// has one is not queued again: the existing review's id comes back.
func (s *Store) EnqueueReview(r SmartReview) (int64, error) {
	created := r.CreatedAt
	if created.IsZero() {
		created = time.Now()
	}
	var testID any
	if r.TestID != nil {
		testID = *r.TestID
	}
	res, err := s.db.Exec(`INSERT INTO smart_reviews (test_id, node, component, trigger, target, state, not_before, created_at)
		VALUES (?, ?, ?, ?, ?, 'pending', ?, ?) ON CONFLICT DO NOTHING`,
		testID, r.Node, r.Component, r.Trigger, r.Target, smartTS(r.NotBefore), smartTS(created))
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return res.LastInsertId()
	}
	var id int64
	err = s.db.QueryRow(`SELECT id FROM smart_reviews WHERE test_id = ?`, testID).Scan(&id)
	return id, err
}

const smartReviewCols = `id, test_id, node, component, trigger, target, state, verdict, confidence, summary, reasons, array_risk,
	actions, raw_text, cost_usd, tokens, attempts, not_before, created_at, finished_at, score, base_verdict`

func scanReview(row interface{ Scan(...any) error }) (SmartReview, error) {
	var r SmartReview
	var testID sql.NullInt64
	var verdict sql.NullString
	var reasons, actions, notBefore, created, finished string
	var score sql.NullInt64
	if err := row.Scan(&r.ID, &testID, &r.Node, &r.Component, &r.Trigger, &r.Target, &r.State, &verdict, &r.Confidence, &r.Summary,
		&reasons, &r.ArrayRisk, &actions, &r.RawText, &r.CostUSD, &r.Tokens, &r.Attempts, &notBefore, &created, &finished, &score, &r.BaseVerdict); err != nil {
		return SmartReview{}, err
	}
	if testID.Valid {
		v := testID.Int64
		r.TestID = &v
	}
	if score.Valid {
		v := int(score.Int64)
		r.Score = &v
	}
	r.Verdict = verdict.String
	r.Reasons, r.Actions = json.RawMessage(reasons), json.RawMessage(actions)
	r.NotBefore, r.CreatedAt, r.FinishedAt = parseTS(notBefore), parseTS(created), parseTS(finished)
	return r, nil
}

// NextPendingReview returns the oldest pending review that may start at now.
func (s *Store) NextPendingReview(now time.Time) (SmartReview, bool, error) {
	r, err := scanReview(s.db.QueryRow(`SELECT `+smartReviewCols+` FROM smart_reviews
		WHERE state = 'pending' AND not_before <= ? ORDER BY created_at, id LIMIT 1`, smartTS(now)))
	if errors.Is(err, sql.ErrNoRows) {
		return SmartReview{}, false, nil
	}
	return r, err == nil, err
}

// FinishReview writes the outcome of a review.
func (s *Store) FinishReview(id int64, o ReviewOutcome) error {
	var verdict any
	if o.Verdict != "" {
		verdict = o.Verdict
	}
	reasons, actions := o.Reasons, o.Actions
	if len(reasons) == 0 {
		reasons = json.RawMessage("[]")
	}
	if len(actions) == 0 {
		actions = json.RawMessage("[]")
	}
	var score any
	if o.Score != nil {
		score = *o.Score
	}
	res, err := s.db.Exec(`UPDATE smart_reviews SET state = ?, target = ?, verdict = ?, confidence = ?, summary = ?, reasons = ?,
		array_risk = ?, actions = ?, raw_text = ?, cost_usd = ?, tokens = ?, attempts = ?, not_before = ?, finished_at = ?, score = ?,
		base_verdict = ? WHERE id = ?`,
		o.State, o.Target, verdict, o.Confidence, o.Summary, string(reasons), o.ArrayRisk, string(actions), o.RawText,
		o.CostUSD, o.Tokens, o.Attempts, smartTS(o.NotBefore), smartTS(o.FinishedAt), score, o.BaseVerdict, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// LatestReview returns the newest review of a component.
func (s *Store) LatestReview(component string) (SmartReview, bool, error) {
	r, err := scanReview(s.db.QueryRow(`SELECT `+smartReviewCols+` FROM smart_reviews
		WHERE component = ? ORDER BY created_at DESC, id DESC LIMIT 1`, component))
	if errors.Is(err, sql.ErrNoRows) {
		return SmartReview{}, false, nil
	}
	return r, err == nil, err
}

// smartKeepNewest is how many of a disk's newest tests keep their payload
// whatever their age.
const smartKeepNewest = 3

// pruneSmartPayloads clears the payload of tests that ended before cutoff,
// except the newest smartKeepNewest tests of each disk. The rows stay.
func (s *Store) pruneSmartPayloads(cutoff time.Time) (int64, error) {
	return pruneBatched(s.deleteLimited(`UPDATE smart_tests SET payload = NULL WHERE id IN
		(SELECT id FROM (SELECT id, payload, ended_at,
			row_number() OVER (PARTITION BY node, component ORDER BY ended_at DESC, id DESC) AS n FROM smart_tests)
		 WHERE payload IS NOT NULL AND ended_at < ? AND n > `+strconv.Itoa(smartKeepNewest)+` LIMIT ?)`, textBound(cutoff)))
}

// SmartTestByID returns one stored test.
func (s *Store) SmartTestByID(id int64) (SmartTest, bool, error) {
	rows, err := s.smartTestsWhere(`WHERE id = ?`, id)
	if err != nil || len(rows) == 0 {
		return SmartTest{}, false, err
	}
	return rows[0], true, nil
}

// SmartReviews lists the reviews of a component, newest first; limit 0 lists all.
func (s *Store) SmartReviews(component string, limit int) ([]SmartReview, error) {
	q := `SELECT ` + smartReviewCols + ` FROM smart_reviews WHERE component = ? ORDER BY created_at DESC, id DESC`
	args := []any{component}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SmartReview
	for rows.Next() {
		r, err := scanReview(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ReleaseDeferredReviews makes the deferred reviews whose time has come
// pending again and returns how many there were.
func (s *Store) ReleaseDeferredReviews(now time.Time) (int64, error) {
	res, err := s.db.Exec(`UPDATE smart_reviews SET state = 'pending' WHERE state = 'deferred' AND not_before <= ?`, smartTS(now))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// RequeueFailedReview makes a failed review pending again, keeping its test,
// with created_at set to now so it is the newest review of its disk. It
// reports false when the review is not failed.
func (s *Store) RequeueFailedReview(id int64, now time.Time) (bool, error) {
	res, err := s.db.Exec(`UPDATE smart_reviews SET state = 'pending', attempts = 0, not_before = '', finished_at = '',
		created_at = ? WHERE id = ? AND state = 'failed'`, smartTS(now), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ClaimReview moves a pending review's not_before, so that a review that is
// being run is not offered again until then.
func (s *Store) ClaimReview(id int64, notBefore time.Time) error {
	res, err := s.db.Exec(`UPDATE smart_reviews SET not_before = ? WHERE id = ? AND state = 'pending'`, smartTS(notBefore), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// LastScoredReview returns the newest done review of a component that has a
// score: the score at the disk's last review.
func (s *Store) LastScoredReview(component string) (SmartReview, bool, error) {
	r, err := scanReview(s.db.QueryRow(`SELECT `+smartReviewCols+` FROM smart_reviews
		WHERE component = ? AND state = 'done' AND score IS NOT NULL ORDER BY created_at DESC, id DESC LIMIT 1`, component))
	if errors.Is(err, sql.ErrNoRows) {
		return SmartReview{}, false, nil
	}
	return r, err == nil, err
}
