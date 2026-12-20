package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestUsernameCaseInsensitiveUnique(t *testing.T) {
	s := openTemp(t)
	id, err := s.CreateUser(User{Username: "Alice", PasswordHash: "$argon2id$x", Role: "admin"})
	if err != nil || id == 0 {
		t.Fatalf("create: %d %v", id, err)
	}
	if _, err := s.CreateUser(User{Username: "ALICE", Role: "viewer"}); !errors.Is(err, ErrUserExists) {
		t.Fatalf("second create: %v, want ErrUserExists", err)
	}
	u, ok, err := s.UserByName("aLiCe")
	if err != nil || !ok {
		t.Fatalf("lookup: %v %v", ok, err)
	}
	if u.Username != "Alice" || u.Role != "admin" || u.Source != "local" || u.PasswordHash != "$argon2id$x" {
		t.Errorf("user: %+v", u)
	}
	if _, ok, _ := s.UserByName("bob"); ok {
		t.Error("unknown user found")
	}
	if _, err := s.CreateUser(User{Username: "bob", Role: "root"}); err == nil {
		t.Error("role root accepted")
	}
}

func TestUserUpdateDeleteList(t *testing.T) {
	s := openTemp(t)
	id, _ := s.CreateUser(User{Username: "bob", Role: "viewer"})
	if _, err := s.CreateUser(User{Username: "ann", Role: "admin", Source: "oidc"}); err != nil {
		t.Fatal(err)
	}
	role, dis, must, hash := "admin", true, true, "$h"
	locked := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	fc := 3
	if err := s.UpdateUser(id, UserPatch{Role: &role, Disabled: &dis, MustChangePassword: &must, PasswordHash: &hash,
		FailedCount: &fc, LockedUntil: &locked}); err != nil {
		t.Fatal(err)
	}
	u, _, _ := s.UserByName("bob")
	if u.Role != "admin" || !u.Disabled || !u.MustChangePassword || u.PasswordHash != "$h" || u.FailedCount != 3 || !u.LockedUntil.Equal(locked) {
		t.Errorf("after patch: %+v", u)
	}
	if u.UpdatedAt.IsZero() {
		t.Error("updated_at not set")
	}
	// An empty patch changes nothing and is not an error.
	if err := s.UpdateUser(id, UserPatch{}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateUser(9999, UserPatch{Role: &role}); !errors.Is(err, ErrNoUser) {
		t.Errorf("unknown id: %v", err)
	}
	all, err := s.Users()
	if err != nil || len(all) != 2 || all[0].Username != "ann" {
		t.Fatalf("users: %+v %v", all, err)
	}
	if err := s.DeleteUser(id); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.UserByName("bob"); ok {
		t.Error("deleted user found")
	}
	if err := s.DeleteUser(id); !errors.Is(err, ErrNoUser) {
		t.Errorf("second delete: %v", err)
	}
}

func newSession(h, user string, now time.Time) Session {
	return Session{IDHash: h, User: user, Method: "local", CreatedAt: now, LastSeenAt: now,
		ExpiresAt: now.Add(12 * time.Hour), Remote: "192.0.2.7", UserAgent: "agent"}
}

func TestSessionCreateTouchLookup(t *testing.T) {
	s := openTemp(t)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if err := s.CreateSession(newSession("h1", "ann", now)); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession(Session{IDHash: "bad", User: "ann", Method: "ftp"}); err == nil {
		t.Error("method ftp accepted")
	}
	later := now.Add(5 * time.Minute)
	if err := s.TouchSession("h1", later); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.SessionByHash("h1")
	if err != nil || !ok {
		t.Fatalf("lookup: %v %v", ok, err)
	}
	if !got.LastSeenAt.Equal(later) || !got.CreatedAt.Equal(now) || got.Remote != "192.0.2.7" || got.Revoked() {
		t.Errorf("session: %+v", got)
	}
	if _, ok, _ := s.SessionByHash("nope"); ok {
		t.Error("unknown session found")
	}
}

func TestRevokeSessionsExcept(t *testing.T) {
	s := openTemp(t)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for _, h := range []string{"a", "b", "c"} {
		if err := s.CreateSession(newSession(h, "ann", now)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateSession(newSession("z", "bob", now)); err != nil {
		t.Fatal(err)
	}
	n, err := s.RevokeSessions("ann", "local", "b")
	if err != nil || n != 2 {
		t.Fatalf("revoked %d, %v; want 2", n, err)
	}
	for h, want := range map[string]bool{"a": true, "b": false, "c": true, "z": false} {
		got, _, _ := s.SessionByHash(h)
		if got.Revoked() != want {
			t.Errorf("session %s revoked=%v, want %v", h, got.Revoked(), want)
		}
	}
	// Already revoked sessions are not counted again.
	if n, _ := s.RevokeSessions("ann", "local", "b"); n != 0 {
		t.Errorf("second revoke counted %d", n)
	}
	// An empty exception revokes all of the user's sessions.
	if n, _ := s.RevokeSessions("ann", "local", ""); n != 1 {
		t.Errorf("revoke all counted %d, want 1", n)
	}
	list, err := s.UserSessions("ann", "local")
	if err != nil || len(list) != 3 {
		t.Fatalf("user sessions: %d %v", len(list), err)
	}
}

func TestSessionsPrune(t *testing.T) {
	s := openTemp(t)
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	old := now.Add(-30 * 24 * time.Hour)
	if err := s.CreateSession(newSession("expired", "ann", old)); err != nil { // expired 30 days ago
		t.Fatal(err)
	}
	if err := s.CreateSession(newSession("live", "ann", now)); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession(newSession("revoked-old", "ann", now)); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession(newSession("revoked-new", "ann", now)); err != nil {
		t.Fatal(err)
	}
	mustExec(t, s.db, `UPDATE sessions SET revoked_at = ? WHERE id_hash = 'revoked-old'`, old.Format(auditTimeFormat))
	mustExec(t, s.db, `UPDATE sessions SET revoked_at = ? WHERE id_hash = 'revoked-new'`, now.Format(auditTimeFormat))
	n, err := s.PruneStore("sessions", now.Add(-7*24*time.Hour))
	if err != nil || n != 2 {
		t.Fatalf("pruned %d, %v; want 2", n, err)
	}
	for h, want := range map[string]bool{"expired": false, "revoked-old": false, "live": true, "revoked-new": true} {
		if _, ok, _ := s.SessionByHash(h); ok != want {
			t.Errorf("session %s present=%v, want %v", h, ok, want)
		}
	}
}

func TestAuthEventsAddFilterPrune(t *testing.T) {
	s := openTemp(t)
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	evs := []AuthEvent{
		{At: at, Event: "signin", Subject: "ann", Method: "local", Remote: "192.0.2.7", Outcome: "ok"},
		{At: at.Add(time.Minute), Event: "signin", Subject: "bob", Method: "local", Outcome: "fail", Detail: "bad password"},
		{At: at.Add(2 * time.Minute), Event: "user_added", Actor: "ann", Subject: "bob", Outcome: "ok"},
	}
	for _, e := range evs {
		if err := s.AddAuthEvent(e); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.AuthEvents(AuthEventFilter{})
	if err != nil || len(all) != 3 || all[0].Event != "user_added" {
		t.Fatalf("all, newest first: %+v %v", all, err)
	}
	by, _ := s.AuthEvents(AuthEventFilter{User: "bob"})
	if len(by) != 2 {
		t.Errorf("user bob: %d events, want 2 (subject or actor)", len(by))
	}
	by, _ = s.AuthEvents(AuthEventFilter{User: "ann", Event: "signin"})
	if len(by) != 1 || by[0].Subject != "ann" || !by[0].At.Equal(at) {
		t.Errorf("ann signin: %+v", by)
	}
	if page, _ := s.AuthEvents(AuthEventFilter{Limit: 1}); len(page) != 1 {
		t.Errorf("limit: %d", len(page))
	}
	if n, err := s.PruneStore("auth_events", at.Add(90*time.Second)); err != nil || n != 2 {
		t.Fatalf("pruned %d, %v; want 2", n, err)
	}
}

func TestAuthEventNoSecretColumns(t *testing.T) {
	s := openTemp(t)
	rows, err := s.db.Query(`SELECT name FROM pragma_table_info('auth_events')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		n++
		l := strings.ToLower(name)
		for _, bad := range []string{"password", "secret", "token", "hash"} {
			if strings.Contains(l, bad) {
				t.Errorf("auth_events column %q looks like a secret", name)
			}
		}
	}
	if n == 0 {
		t.Fatal("auth_events has no columns")
	}
}

func TestSessionUserCaseInsensitive(t *testing.T) {
	s := openTemp(t)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if err := s.CreateSession(newSession("u1", "ALICE", now)); err != nil {
		t.Fatal(err)
	}
	list, err := s.UserSessions("Alice", "local")
	if err != nil || len(list) != 1 {
		t.Fatalf("UserSessions(Alice): %d %v, want 1", len(list), err)
	}
	n, err := s.RevokeSessions("Alice", "local", "")
	if err != nil || n != 1 {
		t.Fatalf("RevokeSessions(Alice) = %d, %v; want 1", n, err)
	}
	if got, _, _ := s.SessionByHash("u1"); !got.Revoked() {
		t.Error("session of ALICE not revoked")
	}
}

func TestUpdateUserIfHash(t *testing.T) {
	s := openTemp(t)
	id, _ := s.CreateUser(User{Username: "bob", Role: "viewer", PasswordHash: "$old"})
	role := "admin"
	if err := s.UpdateUserIfHash(id, "$other", UserPatch{Role: &role}); !errors.Is(err, ErrHashChanged) {
		t.Fatalf("stale hash: %v", err)
	}
	if u, _, _ := s.UserByName("bob"); u.Role != "viewer" {
		t.Fatal("a stale write changed the row")
	}
	if err := s.UpdateUserIfHash(id, "$old", UserPatch{Role: &role}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateUserIfHash(9999, "$old", UserPatch{Role: &role}); !errors.Is(err, ErrNoUser) {
		t.Fatalf("unknown id: %v", err)
	}
}
