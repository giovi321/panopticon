package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Pref returns the JSON value a user saved under key; ok is false when the
// user never saved it.
func (s *Store) Pref(user, key string) (value json.RawMessage, ok bool, err error) {
	var v string
	err = s.db.QueryRow(`SELECT value FROM user_prefs WHERE username = ? AND key = ?`, user, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return json.RawMessage(v), true, nil
}

// PutPref stores value under the user's key, replacing what was there.
func (s *Store) PutPref(user, key string, value json.RawMessage) error {
	if key == "" {
		return fmt.Errorf("preference key is empty")
	}
	if !json.Valid(value) {
		return fmt.Errorf("preference %s: value is not valid JSON", key)
	}
	_, err := s.db.Exec(`INSERT INTO user_prefs (username, key, value, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (username, key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		user, key, string(value), time.Now().UTC().Format(time.RFC3339))
	return err
}

// DeletePref removes the user's key; a missing key is not an error.
func (s *Store) DeletePref(user, key string) error {
	_, err := s.db.Exec(`DELETE FROM user_prefs WHERE username = ? AND key = ?`, user, key)
	return err
}
