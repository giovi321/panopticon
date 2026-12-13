package store

import (
	"database/sql"
	"errors"
	"time"
)

// Session is a server-side sign-in. IDHash is the SHA-256 of the session id;
// the id itself is never stored.
type Session struct {
	IDHash     string
	User       string
	Method     string // local, env or oidc
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
	Remote     string
	UserAgent  string
	RevokedAt  time.Time
}

// Revoked reports whether the session was ended before it expired.
func (s Session) Revoked() bool { return !s.RevokedAt.IsZero() }

const sessionColumns = `id_hash, user, method, created_at, last_seen_at, expires_at, remote, user_agent, revoked_at`

func scanSession(r interface{ Scan(...any) error }) (Session, error) {
	var x Session
	var created, seen, expires, revoked string
	if err := r.Scan(&x.IDHash, &x.User, &x.Method, &created, &seen, &expires, &x.Remote, &x.UserAgent, &revoked); err != nil {
		return Session{}, err
	}
	x.CreatedAt, x.LastSeenAt, x.ExpiresAt, x.RevokedAt = parseAcctTime(created), parseAcctTime(seen), parseAcctTime(expires), parseAcctTime(revoked)
	return x, nil
}

// CreateSession stores a new session.
func (s *Store) CreateSession(sess Session) error {
	_, err := s.db.Exec(`INSERT INTO sessions (`+sessionColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.IDHash, sess.User, sess.Method, acctTime(sess.CreatedAt), acctTime(sess.LastSeenAt), acctTime(sess.ExpiresAt),
		sess.Remote, sess.UserAgent, acctTime(sess.RevokedAt))
	return err
}

// SessionByHash finds a session, revoked or expired ones included; the caller
// checks them.
func (s *Store) SessionByHash(h string) (Session, bool, error) {
	x, err := scanSession(s.db.QueryRow(`SELECT `+sessionColumns+` FROM sessions WHERE id_hash = ?`, h))
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, false, nil
	}
	return x, err == nil, err
}

// TouchSession sets the last seen time of a session.
func (s *Store) TouchSession(h string, now time.Time) error {
	_, err := s.db.Exec(`UPDATE sessions SET last_seen_at = ? WHERE id_hash = ?`, acctTime(now), h)
	return err
}

// RevokeSessions ends every session of a user that is not revoked yet and was
// signed in with method, except the one with hash exceptHash (empty: none),
// and returns how many it ended. The name matches without regard to case. A
// user is the pair of a name and a sign-in method: an environment user and a
// database user of the same name share nothing.
func (s *Store) RevokeSessions(user, method, exceptHash string) (int, error) {
	res, err := s.db.Exec(`UPDATE sessions SET revoked_at = ? WHERE user = ? COLLATE NOCASE AND method = ? AND revoked_at = '' AND id_hash <> ?`,
		acctTime(time.Now()), user, method, exceptHash)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// UserSessions lists the sessions of a user signed in with method, newest
// first. The name matches without regard to case.
func (s *Store) UserSessions(user, method string) ([]Session, error) {
	rows, err := s.db.Query(`SELECT `+sessionColumns+` FROM sessions WHERE user = ? COLLATE NOCASE AND method = ? ORDER BY created_at DESC, id_hash`, user, method)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		x, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// pruneSessions deletes the sessions that expired, or were revoked, before
// cutoff.
func (s *Store) pruneSessions(cutoff time.Time) (int64, error) {
	c := acctTime(cutoff)
	return pruneBatched(s.deleteLimited(`DELETE FROM sessions WHERE id_hash IN
		(SELECT id_hash FROM sessions WHERE expires_at < ? OR (revoked_at <> '' AND revoked_at < ?) LIMIT ?)`, c, c))
}
