package actor_test

import (
	"context"
	"testing"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/auth"
)

func TestFrom(t *testing.T) {
	ctx := context.Background()
	if got := actor.From(ctx); got != "unknown" {
		t.Fatalf("empty: %q", got)
	}
	ctx = auth.WithUser(ctx, &auth.User{Name: "ops-laptop", Method: "token"})
	if got := actor.From(ctx); got != "ops-laptop" {
		t.Fatalf("user: %q", got)
	}
	if got := actor.From(actor.With(ctx, "triage")); got != "triage" {
		t.Fatalf("explicit wins: %q", got)
	}
	if got := actor.From(actor.With(context.Background(), "")); got != "unknown" {
		t.Fatalf("empty explicit: %q", got)
	}
}
