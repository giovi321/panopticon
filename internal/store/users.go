package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ErrUserExists is returned by CreateUser for a username already taken,
// compared without regard to case.
var ErrUserExists = errors.New("user already exists")

// ErrNoUser is returned for a user id that does not exist.
var ErrNoUser = errors.New("no such user")

// User is an account in the database. Users from the environment are not rows.
// PasswordHash is a PHC string, empty for an OIDC user; it never leaves the
// server.
type User struct {
	ID                 int64
	Username           string
	Source             string // local or oidc
	PasswordHash       string
	Role               string // admin or viewer
	Disabled           bool
	MustChangePassword bool
	CreatedAt          time.Time
	CreatedBy          string
	UpdatedAt          time.Time
	PasswordChangedAt  time.Time
	LastSignInAt       time.Time
	LastSignInMethod   string
	FailedCount        int
	LockedUntil        time.Time
}

// UserPatch lists the fields UpdateUser changes; a nil field stays as it is.
type UserPatch struct {
	Role               *string
	Disabled           *bool
	MustChangePassword *bool
	PasswordHash       *string
	PasswordChangedAt  *time.Time
	LastSignInAt       *time.Time
	LastSignInMethod   *string
	FailedCount        *int
	LockedUntil        *time.Time
}

// acctTime is the fixed width UTC form of the account tables' times, so text
// order equals time order.
func acctTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(auditTimeFormat)
}

func parseAcctTime(s string) time.Time {
	t, _ := time.Parse(auditTimeFormat, s)
	return t
}

const userColumns = `id, username, source, password_hash, role, disabled, must_change_password, created_at, created_by,
	updated_at, password_changed_at, last_sign_in_at, last_sign_in_method, failed_count, locked_until`

func scanUser(r interface{ Scan(...any) error }) (User, error) {
	var u User
	var dis, must int
	var created, updated, pwChanged, lastIn, locked string
	if err := r.Scan(&u.ID, &u.Username, &u.Source, &u.PasswordHash, &u.Role, &dis, &must, &created, &u.CreatedBy,
		&updated, &pwChanged, &lastIn, &u.LastSignInMethod, &u.FailedCount, &locked); err != nil {
		return User{}, err
	}
	u.Disabled, u.MustChangePassword = dis != 0, must != 0
	u.CreatedAt, u.UpdatedAt, u.PasswordChangedAt = parseAcctTime(created), parseAcctTime(updated), parseAcctTime(pwChanged)
	u.LastSignInAt, u.LockedUntil = parseAcctTime(lastIn), parseAcctTime(locked)
	return u, nil
}

// CreateUser adds a user and returns its id. An empty Source is local, an
// empty Role is viewer, a zero CreatedAt is now. A username taken in any case
// gives ErrUserExists.
func (s *Store) CreateUser(u User) (int64, error) {
	if u.Source == "" {
		u.Source = "local"
	}
	if u.Role == "" {
		u.Role = "viewer"
	}
	if u.CreatedAt.IsZero() {
		u.CreatedAt = time.Now()
	}
	if u.UpdatedAt.IsZero() {
		u.UpdatedAt = u.CreatedAt
	}
	res, err := s.db.Exec(`INSERT INTO users (username, source, password_hash, role, disabled, must_change_password,
		created_at, created_by, updated_at, password_changed_at, last_sign_in_at, last_sign_in_method, failed_count, locked_until)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.Username, u.Source, u.PasswordHash, u.Role, b2i(u.Disabled), b2i(u.MustChangePassword),
		acctTime(u.CreatedAt), u.CreatedBy, acctTime(u.UpdatedAt), acctTime(u.PasswordChangedAt),
		acctTime(u.LastSignInAt), u.LastSignInMethod, u.FailedCount, acctTime(u.LockedUntil))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed: users.username") {
			return 0, ErrUserExists
		}
		return 0, err
	}
	return res.LastInsertId()
}

// UserByName finds a user by username, ignoring case.
func (s *Store) UserByName(name string) (User, bool, error) {
	u, err := scanUser(s.db.QueryRow(`SELECT `+userColumns+` FROM users WHERE username = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false, nil
	}
	return u, err == nil, err
}

// Users lists every user, ordered by username.
func (s *Store) Users() ([]User, error) {
	rows, err := s.db.Query(`SELECT ` + userColumns + ` FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UpdateUser changes the fields set in f and stamps updated_at. An empty patch
// changes nothing. An unknown id gives ErrNoUser.
func (s *Store) UpdateUser(id int64, f UserPatch) error {
	return s.updateUser(id, f, nil)
}

// ErrHashChanged says the stored password hash is no longer the one the
// caller expected.
var ErrHashChanged = errors.New("password hash changed")

// UpdateUserIfHash is UpdateUser that applies only while the stored password
// hash still equals wantHash. Otherwise nothing changes and it returns
// ErrHashChanged. An unknown id gives ErrNoUser.
func (s *Store) UpdateUserIfHash(id int64, wantHash string, f UserPatch) error {
	return s.updateUser(id, f, &wantHash)
}

func (s *Store) updateUser(id int64, f UserPatch, wantHash *string) error {
	var set []string
	var args []any
	add := func(col string, v any) {
		set = append(set, col+" = ?")
		args = append(args, v)
	}
	if f.Role != nil {
		add("role", *f.Role)
	}
	if f.Disabled != nil {
		add("disabled", b2i(*f.Disabled))
	}
	if f.MustChangePassword != nil {
		add("must_change_password", b2i(*f.MustChangePassword))
	}
	if f.PasswordHash != nil {
		add("password_hash", *f.PasswordHash)
	}
	if f.PasswordChangedAt != nil {
		add("password_changed_at", acctTime(*f.PasswordChangedAt))
	}
	if f.LastSignInAt != nil {
		add("last_sign_in_at", acctTime(*f.LastSignInAt))
	}
	if f.LastSignInMethod != nil {
		add("last_sign_in_method", *f.LastSignInMethod)
	}
	if f.FailedCount != nil {
		add("failed_count", *f.FailedCount)
	}
	if f.LockedUntil != nil {
		add("locked_until", acctTime(*f.LockedUntil))
	}
	if len(set) == 0 {
		return nil
	}
	add("updated_at", acctTime(time.Now()))
	args = append(args, id)
	where := ` WHERE id = ?`
	if wantHash != nil {
		where += ` AND password_hash = ?`
		args = append(args, *wantHash)
	}
	res, err := s.db.Exec(`UPDATE users SET `+strings.Join(set, ", ")+where, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if wantHash != nil {
			var one int
			if s.db.QueryRow(`SELECT 1 FROM users WHERE id = ?`, id).Scan(&one) == nil {
				return ErrHashChanged
			}
		}
		return ErrNoUser
	}
	return nil
}

// DeleteUser removes a user and ends its sessions in the same transaction, so
// a user created later under the same name cannot inherit one. An unknown id
// gives ErrNoUser.
func (s *Store) DeleteUser(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var name, source string
	if err := tx.QueryRow(`SELECT username, source FROM users WHERE id = ?`, id).Scan(&name, &source); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoUser
		}
		return err
	}
	if _, err := tx.Exec(`UPDATE sessions SET revoked_at = ? WHERE user = ? COLLATE NOCASE AND method = ? AND revoked_at = ''`, acctTime(time.Now()), name, source); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM users WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}
