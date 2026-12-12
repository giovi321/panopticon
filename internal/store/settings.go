package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Setting returns the JSON value stored under key; ok is false when the key
// was never saved.
func (s *Store) Setting(key string) (value json.RawMessage, ok bool, err error) {
	var v string
	err = s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return json.RawMessage(v), true, nil
}

// PutSetting stores value under key, replacing what was there. value must
// be valid JSON.
func (s *Store) PutSetting(key string, value json.RawMessage) error {
	if key == "" {
		return fmt.Errorf("setting key is empty")
	}
	if !json.Valid(value) {
		return fmt.Errorf("setting %s: value is not valid JSON", key)
	}
	_, err := s.db.Exec(`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at, updated_by = ''`,
		key, string(value), time.Now().UTC().Format(auditTimeFormat))
	return err
}

// DeleteSetting removes key; a missing key is not an error.
func (s *Store) DeleteSetting(key string) error {
	_, err := s.db.Exec(`DELETE FROM settings WHERE key = ?`, key)
	return err
}

// SettingRow is one change in a PutSettings batch: store Value under Key, or
// remove Key when Delete is set.
type SettingRow struct {
	Key    string
	Value  json.RawMessage
	Delete bool
}

// StoredSetting is a stored setting with who saved it and when.
type StoredSetting struct {
	Key       string
	Value     json.RawMessage
	UpdatedAt time.Time
	UpdatedBy string
}

// SettingRows returns the stored settings whose key starts with prefix (all
// of them when prefix is empty), ordered by key.
func (s *Store) SettingRows(prefix string) ([]StoredSetting, error) {
	rows, err := s.db.Query(`SELECT key, value, updated_at, updated_by FROM settings
		WHERE substr(CAST(key AS BLOB), 1, ?) = CAST(? AS BLOB) ORDER BY key`, len(prefix), prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredSetting
	for rows.Next() {
		var r StoredSetting
		var v, at string
		if err := rows.Scan(&r.Key, &v, &at, &r.UpdatedBy); err != nil {
			return nil, err
		}
		r.Value = json.RawMessage(v)
		r.UpdatedAt = parseTS(at)
		out = append(out, r)
	}
	return out, rows.Err()
}

// PutSettings applies rows in one transaction and writes one audit row per
// key with the old and new JSON. Any invalid row, or an unknown via, stores
// nothing. A row that changes nothing (same JSON as stored, or a delete of a
// missing key) is skipped and writes no audit row.
func (s *Store) PutSettings(rows []SettingRow, actor, via string) error {
	return s.PutConfig(rows, nil, actor, via)
}

// checkSettingRows refuses rows that cannot be stored.
func checkSettingRows(rows []SettingRow) error {
	for _, r := range rows {
		if r.Key == "" {
			return fmt.Errorf("setting key is empty")
		}
		if !r.Delete && !json.Valid(r.Value) {
			return fmt.Errorf("setting %s: value is not valid JSON", r.Key)
		}
	}
	return nil
}

// putSettingsTx writes rows inside tx.
func putSettingsTx(tx *sql.Tx, rows []SettingRow, now time.Time, actor, via string) error {
	for _, r := range rows {
		var old *string
		var o string
		switch err := tx.QueryRow(`SELECT value FROM settings WHERE key = ?`, r.Key).Scan(&o); {
		case err == nil:
			old = &o
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		if r.Delete && old == nil || !r.Delete && old != nil && *old == string(r.Value) {
			continue
		}
		var next *string
		if r.Delete {
			if _, err := tx.Exec(`DELETE FROM settings WHERE key = ?`, r.Key); err != nil {
				return err
			}
		} else {
			v := string(r.Value)
			next = &v
			if _, err := tx.Exec(`INSERT INTO settings (key, value, updated_at, updated_by) VALUES (?, ?, ?, ?)
				ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at, updated_by = excluded.updated_by`,
				r.Key, v, now.Format(auditTimeFormat), actor); err != nil {
				return err
			}
		}
		if err := insertAudit(tx, now, actor, via, r.Key, old, next); err != nil {
			return err
		}
	}
	return nil
}
