package store

import (
	"strings"
	"time"
)

// RevokeSession ends one session by its hash, if it is not revoked yet, and
// reports whether it did.
func (s *Store) RevokeSession(h string) (bool, error) {
	res, err := s.db.Exec(`UPDATE sessions SET revoked_at = ? WHERE id_hash = ? AND revoked_at = ''`, acctTime(time.Now()), h)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RevokeSessionsByMethod ends every session that is not revoked yet and was
// signed in with one of methods, and returns how many it ended.
func (s *Store) RevokeSessionsByMethod(methods []string) (int, error) {
	if len(methods) == 0 {
		return 0, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(methods)), ",")
	args := []any{acctTime(time.Now())}
	for _, m := range methods {
		args = append(args, m)
	}
	res, err := s.db.Exec(`UPDATE sessions SET revoked_at = ? WHERE revoked_at = '' AND method IN (`+marks+`)`, args...)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}
