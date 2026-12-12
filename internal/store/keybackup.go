package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// KeyBackupSetting is the settings row that keeps the state of the secrets
// key backup. It is not a registry key: the resolver ignores it, the way it
// ignores the stack light document, and it never holds the key.
const KeyBackupSetting = "secrets_key_backup"

// KeyBackupAudit is the audit key written with every backup.
const KeyBackupAudit = "secrets-key-export"

// keyBackupKeep is how many backup times the row keeps for the rate limit.
const keyBackupKeep = 8

// KeyBackup is the durable state of the secrets key backup: when, by whom
// and for which key id the last one was made, and the times of the recent
// ones.
type KeyBackup struct {
	At     time.Time
	Actor  string
	KeyID  string
	Recent []time.Time // oldest first, at most keyBackupKeep
}

type keyBackupDoc struct {
	At     string   `json:"at"`
	Actor  string   `json:"actor"`
	KeyID  string   `json:"keyId"`
	Recent []string `json:"recent,omitempty"`
}

// RecordKeyBackup writes the audit row of a key backup and the durable
// backup state in one transaction: either both are stored or neither. It
// never takes the key, only its id.
func (s *Store) RecordKeyBackup(actor, via, keyID string, at time.Time) error {
	if err := checkVia(via); err != nil {
		return err
	}
	at = at.UTC()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var prev keyBackupDoc
	var old string
	switch err := tx.QueryRow(`SELECT value FROM settings WHERE key = ?`, KeyBackupSetting).Scan(&old); {
	case err == nil:
		if json.Unmarshal([]byte(old), &prev) != nil {
			prev = keyBackupDoc{}
		}
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	doc := keyBackupDoc{At: at.Format(auditTimeFormat), Actor: actor, KeyID: keyID}
	recent := []time.Time{}
	for _, r := range prev.Recent {
		recent = append(recent, parseTS(r))
	}
	recent = append(recent, at)
	if len(recent) > keyBackupKeep {
		recent = recent[len(recent)-keyBackupKeep:]
	}
	for _, t := range recent {
		doc.Recent = append(doc.Recent, t.Format(auditTimeFormat))
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	exported := "exported"
	if err := insertAudit(tx, at, actor, via, KeyBackupAudit, nil, &exported); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO settings (key, value, updated_at, updated_by) VALUES (?, ?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at, updated_by = excluded.updated_by`,
		KeyBackupSetting, string(raw), at.Format(auditTimeFormat), actor); err != nil {
		return err
	}
	return tx.Commit()
}

// LastKeyBackup reads the durable backup state; ok is false when no backup
// was ever made. It does not depend on the settings audit, so the audit
// retention does not blank it.
func (s *Store) LastKeyBackup() (KeyBackup, bool, error) {
	raw, ok, err := s.Setting(KeyBackupSetting)
	if err != nil || !ok {
		return KeyBackup{}, false, err
	}
	var d keyBackupDoc
	if err := json.Unmarshal(raw, &d); err != nil {
		return KeyBackup{}, false, fmt.Errorf("setting %s: %w", KeyBackupSetting, err)
	}
	out := KeyBackup{At: parseTS(d.At), Actor: d.Actor, KeyID: d.KeyID}
	for _, r := range d.Recent {
		out.Recent = append(out.Recent, parseTS(r))
	}
	return out, true, nil
}
