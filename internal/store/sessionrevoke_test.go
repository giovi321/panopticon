package store

import (
	"testing"
	"time"
)

func TestRevokeSessionEndsOnlyThatOne(t *testing.T) {
	s := openTemp(t)
	now := time.Now()
	for _, h := range []string{"h1", "h2"} {
		if err := s.CreateSession(Session{IDHash: h, User: "alex", Method: "local", CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := s.RevokeSession("h1"); err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	if ok, _ := s.RevokeSession("h1"); ok {
		t.Error("revoked twice")
	}
	a, _, _ := s.SessionByHash("h1")
	b, _, _ := s.SessionByHash("h2")
	if !a.Revoked() || b.Revoked() {
		t.Fatalf("%+v %+v", a, b)
	}
}

func TestRevokeSessionsByMethod(t *testing.T) {
	s := openTemp(t)
	now := time.Now()
	for _, x := range []struct{ h, user, method string }{
		{"h1", "alex", "oidc"}, {"h2", "robin", "oidc"}, {"h3", "sam", "local"}, {"h4", "root1", "env"},
	} {
		if err := s.CreateSession(Session{IDHash: x.h, User: x.user, Method: x.method, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	if ok, _ := s.RevokeSession("h2"); !ok {
		t.Fatal("setup")
	}
	n, err := s.RevokeSessionsByMethod([]string{"oidc"})
	if err != nil || n != 1 {
		t.Fatalf("revoked %d, %v; want 1 (h2 was already ended)", n, err)
	}
	for h, want := range map[string]bool{"h1": true, "h2": true, "h3": false, "h4": false} {
		if x, _, _ := s.SessionByHash(h); x.Revoked() != want {
			t.Errorf("%s revoked = %v, want %v", h, x.Revoked(), want)
		}
	}
	if n, err := s.RevokeSessionsByMethod(nil); err != nil || n != 0 {
		t.Errorf("no methods: %d %v", n, err)
	}
	if n, err := s.RevokeSessionsByMethod([]string{"local", "env"}); err != nil || n != 2 {
		t.Errorf("two methods: %d %v", n, err)
	}
}

func TestDeleteUserEndsItsSessions(t *testing.T) {
	s := openTemp(t)
	now := time.Now()
	id, err := s.CreateUser(User{Username: "sam", Role: "viewer"})
	if err != nil {
		t.Fatal(err)
	}
	for h, u := range map[string]string{"s1": "sam", "s2": "sam", "k1": "kim"} {
		if err := s.CreateSession(Session{IDHash: h, User: u, Method: "local", CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteUser(id); err != nil {
		t.Fatal(err)
	}
	for h, want := range map[string]bool{"s1": true, "s2": true, "k1": false} {
		x, _, _ := s.SessionByHash(h)
		if x.Revoked() != want {
			t.Errorf("session %s revoked = %v, want %v", h, x.Revoked(), want)
		}
	}
	if err := s.DeleteUser(id); err != ErrNoUser {
		t.Errorf("second delete = %v, want ErrNoUser", err)
	}
}
