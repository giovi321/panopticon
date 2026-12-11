package store

import (
	"fmt"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

// SeedRuleSet adds rs once under the meta key, whatever the rules table
// holds: a later set of default rules (the Docker rules) reaches databases
// that were seeded before it existed, and is never added twice. A rule of
// the set the owner deleted is not recreated. Existing rules are not
// touched. Call it after SeedRules, so a fresh database gets the base rules
// first.
func (s *Store) SeedRuleSet(key string, rs []engine.Rule) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM meta WHERE key = ?`, key).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	for _, r := range rs {
		nr, err := r.Normalize()
		if err != nil {
			return fmt.Errorf("default rule %q: %w", r.Name, err)
		}
		if _, err := insertRule(tx, nr); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO meta (key, value) VALUES (?, ?)`, key, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	return tx.Commit()
}

// ForgetImportKeys drops the recorded import keys that start with prefix,
// so a forgotten node that comes back gets its links drawn again.
func (s *Store) ForgetImportKeys(prefix string) error {
	esc := strings.NewReplacer(`\`, `\`, `%`, `\%`, `_`, `\_`).Replace(prefix)
	_, err := s.db.Exec(`DELETE FROM map_imported WHERE key LIKE ? ESCAPE '\'`, esc+"%")
	return err
}
