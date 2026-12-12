package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// SealedSecret is an encrypted secret as stored: the store never sees the
// plaintext.
type SealedSecret struct {
	Ciphertext []byte
	Nonce      []byte
	KeyID      []byte
}

// secretAuditKey is the audit key of a secret, kept apart from setting keys.
func secretAuditKey(name string) string { return "secret:" + name }

// PutSecret stores sealed under name and audits it as set or replaced.
func (s *Store) PutSecret(name string, sealed SealedSecret, actor, via string) error {
	if name == "" {
		return fmt.Errorf("secret name is empty")
	}
	if err := checkVia(via); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM secrets WHERE name = ?`, name).Scan(&n); err != nil {
		return err
	}
	now := time.Now().UTC()
	if _, err := tx.Exec(`INSERT INTO secrets (name, ciphertext, nonce, key_id, updated_at, updated_by) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (name) DO UPDATE SET ciphertext = excluded.ciphertext, nonce = excluded.nonce, key_id = excluded.key_id,
		updated_at = excluded.updated_at, updated_by = excluded.updated_by`,
		name, sealed.Ciphertext, sealed.Nonce, sealed.KeyID, now.Format(auditTimeFormat), actor); err != nil {
		return err
	}
	what := "set"
	if n > 0 {
		what = "replaced"
	}
	if err := insertAudit(tx, now, actor, via, secretAuditKey(name), nil, &what); err != nil {
		return err
	}
	return tx.Commit()
}

// Secret returns the sealed secret stored under name; ok is false when there
// is none.
func (s *Store) Secret(name string) (SealedSecret, bool, error) {
	var r SealedSecret
	err := s.db.QueryRow(`SELECT ciphertext, nonce, key_id FROM secrets WHERE name = ?`, name).Scan(&r.Ciphertext, &r.Nonce, &r.KeyID)
	if errors.Is(err, sql.ErrNoRows) {
		return SealedSecret{}, false, nil
	}
	if err != nil {
		return SealedSecret{}, false, err
	}
	return r, true, nil
}

// DeleteSecret removes name and audits it as cleared; a missing secret is
// not an error and writes no audit row.
func (s *Store) DeleteSecret(name, actor, via string) error {
	if err := checkVia(via); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM secrets WHERE name = ?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	cleared := "cleared"
	if err := insertAudit(tx, time.Now().UTC(), actor, via, secretAuditKey(name), nil, &cleared); err != nil {
		return err
	}
	return tx.Commit()
}

// SecretMeta is what is known about a stored secret without opening it.
type SecretMeta struct {
	Name      string
	UpdatedAt time.Time
	UpdatedBy string
}

// SecretsMeta lists the stored secrets by name, without their contents.
func (s *Store) SecretsMeta() ([]SecretMeta, error) {
	rows, err := s.db.Query(`SELECT name, updated_at, updated_by FROM secrets ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SecretMeta
	for rows.Next() {
		var m SecretMeta
		var at string
		if err := rows.Scan(&m.Name, &at, &m.UpdatedBy); err != nil {
			return nil, err
		}
		m.UpdatedAt = parseTS(at)
		out = append(out, m)
	}
	return out, rows.Err()
}
