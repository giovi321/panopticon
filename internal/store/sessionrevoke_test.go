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
