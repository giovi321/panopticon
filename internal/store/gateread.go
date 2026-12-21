package store

import (
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

// The reads the notification gate's bundle needs beyond Issue, Event,
// EventsOf and ListRules. None returns events.

// IssuesByFingerprint lists the earlier openings of a fingerprint: issues of
// that fingerprint opened at or after since, except exclude, newest first.
func (s *Store) IssuesByFingerprint(fingerprint string, since time.Time, exclude int64) ([]engine.Issue, error) {
	return s.queryIssues(`WHERE fingerprint = ? AND id <> ? AND opened >= ? ORDER BY id DESC LIMIT 50`, fingerprint, exclude, ts(since))
}

// IssuesOfRuleSince lists the issues of a rule that are open or snoozed, or
// were opened at or after since, newest first.
func (s *Store) IssuesOfRuleSince(ruleID int64, since time.Time) ([]engine.Issue, error) {
	return s.queryIssues(`WHERE rule_id = ? AND (state IN ('open', 'snoozed') OR opened >= ?) ORDER BY id DESC LIMIT 200`, ruleID, ts(since))
}

// OpenIssuesOnNode lists the open and snoozed issues of a node, newest first.
func (s *Store) OpenIssuesOnNode(node string) ([]engine.Issue, error) {
	return s.queryIssues(`WHERE node = ? AND state IN ('open', 'snoozed') ORDER BY id DESC LIMIT 200`, node)
}

// CountGateRun adds one to the day's count of gate AI requests that stored no
// decision (a late review that held everything). GateRunsToday adds it to the
// distinct run ids of the day's decisions.
func (s *Store) CountGateRun(day string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	key := gateRunsKey + day
	if _, err := tx.Exec(`INSERT INTO meta (key, value) VALUES (?, '1') ON CONFLICT(key) DO UPDATE SET value = CAST(value AS INTEGER) + 1`, key); err != nil {
		return err
	}
	// Counts older than a week are of no use to the budget.
	if t, err := time.Parse("2006-01-02", day); err == nil {
		old := gateRunsKey + t.AddDate(0, 0, -7).Format("2006-01-02")
		if _, err := tx.Exec(`DELETE FROM meta WHERE key LIKE ? AND key < ?`, gateRunsKey+"%", old); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const gateRunsKey = "gate_runs:"
