package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"
)

// listTables maps a list setting to its table. The names are fixed here and
// never come from a caller.
var listTables = map[string]string{
	"channels":       "channels_cfg",
	"probes.checks":  "probe_checks",
	"probes.groups":  "probe_groups",
	"ingest.senders": "ingest_senders",
	"ai.targets":     "ai_targets",
}

// ListRow is one item of a list setting saved in the UI. Config is the item
// as JSON; a secret in it is a reference, never a value. ManagedBy is "ui".
type ListRow struct {
	ID        string
	Position  int
	Config    json.RawMessage
	ManagedBy string
	UpdatedAt time.Time
	UpdatedBy string
}

// ListPut replaces the saved items of one list with Rows, in order. With Keep
// set the items Rows does not name stay as they are. Redact is required: it is
// applied to an item's JSON before it is copied to the audit, so a literal
// secret in a hand-written item never reaches it. A put without it is refused.
type ListPut struct {
	List   string
	Rows   []ListRow
	Keep   bool
	Redact func(json.RawMessage) json.RawMessage
}

// ListRows returns the saved items of a list in their saved order.
func (s *Store) ListRows(list string) ([]ListRow, error) {
	table, ok := listTables[list]
	if !ok {
		return nil, fmt.Errorf("unknown list %q", list)
	}
	rows, err := s.db.Query(`SELECT id, position, config, managed_by, updated_at, updated_by FROM ` + table + ` ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ListRow
	for rows.Next() {
		var r ListRow
		var cfg, at string
		if err := rows.Scan(&r.ID, &r.Position, &cfg, &r.ManagedBy, &at, &r.UpdatedBy); err != nil {
			return nil, err
		}
		r.Config = json.RawMessage(cfg)
		r.UpdatedAt = parseTS(at)
		out = append(out, r)
	}
	return out, rows.Err()
}

// checkListPuts refuses what cannot be stored: an unknown list, an empty or
// repeated id, a config that is not a JSON object.
func checkListPuts(puts []ListPut) error {
	for _, p := range puts {
		if _, ok := listTables[p.List]; !ok {
			return fmt.Errorf("unknown list %q", p.List)
		}
		if p.Redact == nil {
			return fmt.Errorf("%s: a list write needs Redact, so the audit never holds a secret", p.List)
		}
		seen := map[string]bool{}
		for _, r := range p.Rows {
			if r.ID == "" {
				return fmt.Errorf("%s: a row has no id", p.List)
			}
			if seen[r.ID] {
				return fmt.Errorf("%s: id %q appears twice", p.List, r.ID)
			}
			seen[r.ID] = true
			if t := bytes.TrimSpace(r.Config); !json.Valid(t) || len(t) == 0 || t[0] != '{' {
				return fmt.Errorf("%s[%s]: the row must be a JSON object", p.List, r.ID)
			}
		}
	}
	return nil
}

// PutConfig applies setting rows and list replacements in one transaction,
// with one audit row per changed setting key and per changed list item (key
// list[id], old and new the item's JSON). A list put makes Rows the whole
// saved set: items not named are removed. An item that is unchanged keeps its
// position, time and actor and writes no audit row. Any invalid input, or an
// unknown via, stores nothing.
func (s *Store) PutConfig(rows []SettingRow, lists []ListPut, actor, via string) error {
	if err := checkVia(via); err != nil {
		return err
	}
	if err := checkSettingRows(rows); err != nil {
		return err
	}
	if err := checkListPuts(lists); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	if err := putSettingsTx(tx, rows, now, actor, via); err != nil {
		return err
	}
	for _, p := range lists {
		table := listTables[p.List]
		old := map[string]string{}
		pos := map[string]int{}
		cur, err := tx.Query(`SELECT id, config, position FROM ` + table)
		if err != nil {
			return err
		}
		for cur.Next() {
			var id, cfg string
			var n int
			if err := cur.Scan(&id, &cfg, &n); err != nil {
				cur.Close()
				return err
			}
			old[id], pos[id] = cfg, n
		}
		if err := cur.Err(); err != nil {
			cur.Close()
			return err
		}
		cur.Close()
		redact := func(v string) string {
			return string(p.Redact(json.RawMessage(v)))
		}
		keep := map[string]bool{}
		for i, r := range p.Rows {
			if p.Keep {
				// The rows are some of the list's items: they keep the
				// position the caller gives.
				i = r.Position
			}
			keep[r.ID] = true
			next := string(r.Config)
			prev, had := old[r.ID]
			if had && prev == next {
				if pos[r.ID] != i {
					if _, err := tx.Exec(`UPDATE `+table+` SET position = ? WHERE id = ?`, i, r.ID); err != nil {
						return err
					}
				}
				continue
			}
			if _, err := tx.Exec(`INSERT INTO `+table+` (id, position, config, managed_by, updated_at, updated_by) VALUES (?, ?, ?, 'ui', ?, ?)
				ON CONFLICT (id) DO UPDATE SET position = excluded.position, config = excluded.config,
				  managed_by = excluded.managed_by, updated_at = excluded.updated_at, updated_by = excluded.updated_by`,
				r.ID, i, next, now.Format(auditTimeFormat), actor); err != nil {
				return err
			}
			var o *string
			if had {
				rp := redact(prev)
				o = &rp
			}
			rn := redact(next)
			if err := insertAudit(tx, now, actor, via, p.List+"["+r.ID+"]", o, &rn); err != nil {
				return err
			}
		}
		for id, prev := range old {
			if keep[id] || p.Keep {
				continue
			}
			if _, err := tx.Exec(`DELETE FROM `+table+` WHERE id = ?`, id); err != nil {
				return err
			}
			prev = redact(prev)
			if err := insertAudit(tx, now, actor, via, p.List+"["+id+"]", &prev, nil); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
