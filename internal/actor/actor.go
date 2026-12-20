// Package actor names who is behind a change: the signed-in user, the name
// of a token, or a part of Panopticon itself (the in-process triage). It is
// what the audit rows of the MCP write tools and the layout versions record.
package actor

import (
	"context"
	"strings"

	"github.com/giovi321/panopticon/internal/auth"
)

type ctxKey struct{}

// Unknown is the actor when nothing names one.
const Unknown = "unknown"

// Triage is the actor of the in-process triage agent.
const Triage = "triage"

// IsTriage reports whether name is the triage actor, ignoring case, so a
// token named "Triage" is held to the same limits.
func IsTriage(name string) bool { return strings.EqualFold(name, Triage) }

// With returns ctx carrying an explicit actor, for callers that act without
// a request, such as the triage service.
func With(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, ctxKey{}, name)
}

// From returns the explicit actor when one is set, else the name of the
// user in the context (basic and OIDC users, and the name of a bearer
// token), else "unknown".
func From(ctx context.Context) string {
	if n, _ := ctx.Value(ctxKey{}).(string); n != "" {
		return n
	}
	if u := auth.UserFrom(ctx); u != nil && u.Name != "" {
		return u.Name
	}
	return Unknown
}
