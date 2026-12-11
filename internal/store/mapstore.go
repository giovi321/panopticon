package store

import (
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/topo"
)

const linkCols = `id, from_node, to_node, type, failure_passes, note, origin`

// Links lists every link by id.
func (s *Store) Links() ([]topo.Link, error) {
	rows, err := s.db.Query(`SELECT ` + linkCols + ` FROM links ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []topo.Link{}
	for rows.Next() {
		var l topo.Link
		var fp int
		if err := rows.Scan(&l.ID, &l.From, &l.To, &l.Type, &fp, &l.Note, &l.Origin); err != nil {
			return nil, err
		}
		l.FailurePasses = fp != 0
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) InsertLink(l topo.Link) (topo.Link, error) {
	res, err := s.db.Exec(`INSERT INTO links (from_node, to_node, type, failure_passes, note, origin) VALUES (?, ?, ?, ?, ?, ?)`,
		l.From, l.To, l.Type, b2i(l.FailurePasses), l.Note, l.Origin)
	if err != nil {
		return l, err
	}
	l.ID, err = res.LastInsertId()
	return l, err
}

func (s *Store) UpdateLink(l topo.Link) error {
	res, err := s.db.Exec(`UPDATE links SET from_node=?, to_node=?, type=?, failure_passes=?, note=? WHERE id=?`,
		l.From, l.To, l.Type, b2i(l.FailurePasses), l.Note, l.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return topo.ErrNotFound
	}
	return nil
}

func (s *Store) DeleteLink(id int64) error {
	res, err := s.db.Exec(`DELETE FROM links WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return topo.ErrNotFound
	}
	return nil
}

// ImportKeys returns the keys the import has recorded.
func (s *Store) ImportKeys() (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT key FROM map_imported`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

// MarkImported records import keys; a key recorded before stays as it was.
func (s *Store) MarkImported(keys []string, at time.Time) error {
	if len(keys) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, k := range keys {
		if _, err := tx.Exec(`INSERT INTO map_imported (key, at) VALUES (?, ?) ON CONFLICT(key) DO NOTHING`, k, ts(at)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const foldCols = `id, issue_id, fingerprint, rule_id, node, item_key, name, title, at, ended`

func (s *Store) InsertFold(f engine.Fold) (engine.Fold, error) {
	res, err := s.db.Exec(`INSERT INTO folds (issue_id, fingerprint, rule_id, node, item_key, name, title, at, ended) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.IssueID, f.Fingerprint, f.RuleID, f.Node, f.ItemKey, f.Name, f.Title, ts(f.At), ts(f.Ended))
	if err != nil {
		return f, err
	}
	f.ID, err = res.LastInsertId()
	return f, err
}

func (s *Store) EndFold(id int64, at time.Time) error {
	_, err := s.db.Exec(`UPDATE folds SET ended = ? WHERE id = ?`, ts(at), id)
	return err
}

// Folds lists every fold, ended or not, oldest first.
func (s *Store) Folds() ([]engine.Fold, error) {
	return s.folds(``)
}

// ActiveFolds lists the folds that have not ended.
func (s *Store) ActiveFolds() ([]engine.Fold, error) {
	return s.folds(`WHERE ended = ''`)
}

func (s *Store) folds(where string) ([]engine.Fold, error) {
	rows, err := s.db.Query(`SELECT ` + foldCols + ` FROM folds ` + where + ` ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []engine.Fold{}
	for rows.Next() {
		var f engine.Fold
		var at, ended string
		if err := rows.Scan(&f.ID, &f.IssueID, &f.Fingerprint, &f.RuleID, &f.Node, &f.ItemKey, &f.Name, &f.Title, &at, &ended); err != nil {
			return nil, err
		}
		f.At, f.Ended = parseTS(at), parseTS(ended)
		out = append(out, f)
	}
	return out, rows.Err()
}

// withChildren fills each issue's children: the names of the nodes ever
// folded into it, in the order they were folded, each once.
func (s *Store) withChildren(ps []engine.Issue) error {
	if len(ps) == 0 {
		return nil
	}
	idx := make(map[int64]int, len(ps))
	args := make([]any, 0, len(ps))
	for i := range ps {
		idx[ps[i].ID] = i
		args = append(args, ps[i].ID)
		ps[i].Children = []string{}
	}
	q := `SELECT issue_id, name FROM folds WHERE issue_id IN (?` + strings.Repeat(",?", len(args)-1) + `) ORDER BY id`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var pid int64
		var name string
		if err := rows.Scan(&pid, &name); err != nil {
			return err
		}
		p := &ps[idx[pid]]
		dup := false
		for _, c := range p.Children {
			if c == name {
				dup = true
			}
		}
		if !dup {
			p.Children = append(p.Children, name)
		}
	}
	return rows.Err()
}
