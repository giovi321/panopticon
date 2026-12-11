package store

import (
	"database/sql"
	"encoding/json"
	"strings"
)

// renameIssueCards rewrites the saved dashboard layouts, current and
// versioned, for the problems-to-issues rename. Only rows that change are
// updated.
func renameIssueCards(tx *sql.Tx) error {
	for _, q := range []struct{ sel, upd string }{
		{`SELECT rowid, layout FROM dashboards`, `UPDATE dashboards SET layout = ? WHERE rowid = ?`},
		{`SELECT rowid, layout FROM dashboard_versions`, `UPDATE dashboard_versions SET layout = ? WHERE rowid = ?`},
	} {
		type change struct {
			rowid  int64
			layout string
		}
		var changes []change
		rows, err := tx.Query(q.sel)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			var raw string
			if err := rows.Scan(&id, &raw); err != nil {
				rows.Close()
				return err
			}
			// A layout that is not valid JSON is left as it is.
			out, changed, err := rewriteIssueLayout(raw)
			if err == nil && changed {
				changes = append(changes, change{id, out})
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, c := range changes {
			if _, err := tx.Exec(q.upd, c.layout, c.rowid); err != nil {
				return err
			}
		}
	}
	return nil
}

// rewriteIssueLayout renames the problem names inside one layout: a card of
// type problems, the whole term problems of a map card's hl list, and the
// metrics problems.open and problems.critical of stat and figures cards. It
// returns the layout unchanged, with false, when none is found.
func rewriteIssueLayout(raw string) (string, bool, error) {
	var layout map[string]any
	if err := json.Unmarshal([]byte(raw), &layout); err != nil {
		return "", false, err
	}
	changed := false
	cards, _ := layout["cards"].([]any)
	for _, c := range cards {
		card, ok := c.(map[string]any)
		if !ok {
			continue
		}
		if card["type"] == "problems" {
			card["type"] = "issues"
			changed = true
		}
		settings, ok := card["settings"].(map[string]any)
		if !ok {
			continue
		}
		if hl, ok := settings["hl"].(string); ok {
			terms := strings.Split(hl, ",")
			hit := false
			for i, t := range terms {
				if strings.TrimSpace(t) == "problems" {
					terms[i] = strings.Replace(t, "problems", "issues", 1)
					hit = true
				}
			}
			if hit {
				settings["hl"] = strings.Join(terms, ",")
				changed = true
			}
		}
		if m, ok := settings["metric"].(string); ok {
			if n := renameIssueMetric(m); n != m {
				settings["metric"] = n
				changed = true
			}
		}
		if ms, ok := settings["metrics"].([]any); ok {
			for i, v := range ms {
				if m, ok := v.(string); ok {
					if n := renameIssueMetric(m); n != m {
						ms[i] = n
						changed = true
					}
				}
			}
		}
	}
	if !changed {
		return raw, false, nil
	}
	out, err := json.Marshal(layout)
	if err != nil {
		return "", false, err
	}
	return string(out), true, nil
}

func renameIssueMetric(m string) string {
	if m == "problems.open" || m == "problems.critical" {
		return "issues." + strings.TrimPrefix(m, "problems.")
	}
	return m
}
