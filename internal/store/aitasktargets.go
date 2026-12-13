package store

import (
	"fmt"
	"strings"
	"time"
)

// TaskTargets returns the target ids each task lists in the UI, in order,
// keyed by task.
func (s *Store) TaskTargets() (map[string][]string, error) {
	rows, err := s.db.Query(`SELECT task, target_id FROM ai_task_targets ORDER BY task, position`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var task, id string
		if err := rows.Scan(&task, &id); err != nil {
			return nil, err
		}
		out[task] = append(out[task], id)
	}
	return out, rows.Err()
}

// PutTaskTargets makes ids the ordered target list of a task, replacing the
// list saved before, and writes one audit row when the list changed. A task
// name or an id that is empty, or an id listed twice, stores nothing.
func (s *Store) PutTaskTargets(task string, ids []string, actor, via string) error {
	if err := checkVia(via); err != nil {
		return err
	}
	if task == "" {
		return fmt.Errorf("ai.task_targets: a task name is required")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			return fmt.Errorf("ai.task_targets[%s]: an id is empty or listed twice", task)
		}
		seen[id] = true
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old []string
	cur, err := tx.Query(`SELECT target_id FROM ai_task_targets WHERE task = ? ORDER BY position`, task)
	if err != nil {
		return err
	}
	for cur.Next() {
		var id string
		if err := cur.Scan(&id); err != nil {
			cur.Close()
			return err
		}
		old = append(old, id)
	}
	if err := cur.Err(); err != nil {
		cur.Close()
		return err
	}
	cur.Close()
	if strings.Join(old, "\x00") == strings.Join(ids, "\x00") {
		return nil
	}
	if _, err := tx.Exec(`DELETE FROM ai_task_targets WHERE task = ?`, task); err != nil {
		return err
	}
	for i, id := range ids {
		if _, err := tx.Exec(`INSERT INTO ai_task_targets (task, position, target_id, managed_by) VALUES (?, ?, ?, 'ui')`, task, i, id); err != nil {
			return err
		}
	}
	o, n := strings.Join(old, ","), strings.Join(ids, ",")
	if err := insertAudit(tx, time.Now().UTC(), actor, via, "ai.task_targets["+task+"]", &o, &n); err != nil {
		return err
	}
	return tx.Commit()
}
