package store

import (
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

// PutOverride stores the override of a rule for a node (and item key),
// replacing the one already there. The node id is lowercased and the time
// written in UTC.
func (s *Store) PutOverride(ruleID int64, o engine.Override) error {
	at := o.SetAt
	if at.IsZero() {
		at = time.Now()
	}
	_, err := s.db.Exec(`INSERT INTO rule_overrides (rule_id, node, item_key, "raise", raise_for, clear, clear_for, worse, worse_for, set_by, set_at, source)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (rule_id, node, item_key) DO UPDATE SET "raise" = excluded."raise", raise_for = excluded.raise_for,
			clear = excluded.clear, clear_for = excluded.clear_for, worse = excluded.worse, worse_for = excluded.worse_for,
			set_by = excluded.set_by, set_at = excluded.set_at, source = excluded.source`,
		ruleID, strings.ToLower(o.Node), o.Key, o.Raise, o.RaiseFor, o.Clear, o.ClearFor, o.Worse, o.WorseFor,
		o.SetBy, at.UTC().Format(time.RFC3339), o.Source)
	return err
}

// DeleteOverride removes one override; a missing one is not an error.
func (s *Store) DeleteOverride(ruleID int64, node, key string) error {
	_, err := s.db.Exec(`DELETE FROM rule_overrides WHERE rule_id = ? AND node = ? AND item_key = ?`, ruleID, strings.ToLower(node), key)
	return err
}

// attachOverrides reads every override in one query and puts each on its rule.
func (s *Store) attachOverrides(rules []engine.Rule) error {
	rows, err := s.db.Query(`SELECT rule_id, node, item_key, "raise", raise_for, clear, clear_for, worse, worse_for, set_by, set_at, source
		FROM rule_overrides ORDER BY node, item_key`)
	if err != nil {
		return err
	}
	defer rows.Close()
	idx := map[int64]int{}
	for i, r := range rules {
		idx[r.ID] = i
	}
	for rows.Next() {
		var id int64
		var o engine.Override
		var at string
		if err := rows.Scan(&id, &o.Node, &o.Key, &o.Raise, &o.RaiseFor, &o.Clear, &o.ClearFor, &o.Worse, &o.WorseFor, &o.SetBy, &at, &o.Source); err != nil {
			return err
		}
		o.SetAt, _ = time.Parse(time.RFC3339, at)
		if i, ok := idx[id]; ok {
			rules[i].Overrides = append(rules[i].Overrides, o)
		}
	}
	return rows.Err()
}
