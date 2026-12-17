package mcpwrite

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/triage"
)

// agentName is the shape of an issue note's author, as POST
// /api/issues/{ref}/notes checks it.
var agentName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

const maxNoteText = 8000

func (t *Toolset) issueTools() []triage.Tool {
	if t.Engine == nil {
		return nil
	}
	issue := map[string]any{"issue": map[string]any{"type": "string", "description": triage.IssueRefDoc}}
	out := []triage.Tool{
		{
			Name: "ignore_issue", Write: true, Destructive: true, Idempotent: true,
			Description: "Destructive: ignore one issue (the same decision as Ignore in the web UI): it stops paging and stays closed to alerts until unsnooze_issue ends the ignore. Prefer snooze_issue for anything that should come back.",
			Properties:  issue, Required: []string{"issue"},
			Run: t.ignore,
		},
		{
			Name: "add_issue_note", Write: true,
			Description: "Add a note to an issue's thread, written under the name of the caller (an agent note, as POST /api/issues/{ref}/notes). At most 8000 characters; secrets are removed.",
			Properties: map[string]any{
				"issue": issue["issue"],
				"text":  map[string]any{"type": "string", "description": "The note, 1 to 8000 characters"},
			},
			Required: []string{"issue", "text"},
			Run:      t.addNote,
		},
	}
	if t.Acknowledge != nil {
		out = append([]triage.Tool{{
			Name: "ack_issue", Write: true, Idempotent: true,
			Description: "Mark an issue as seen, as opening it in the web UI does: its stack light lamps stop blinking. Nothing else changes; the stack light setting ackOnOpen decides whether it has an effect.",
			Properties:  issue, Required: []string{"issue"},
			Run: t.ack,
		}}, out...)
	}
	return out
}

func (t *Toolset) ack(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Issue json.RawMessage `json:"issue"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	id, err := triage.ResolveIssueArg(t.Engine, a.Issue)
	if err != nil {
		return "", err
	}
	p, err := t.Acknowledge(id)
	if err != nil {
		return "", err
	}
	return asJSON(map[string]any{"id": p.ID, "ref": p.Ref, "title": p.Title, "state": p.State, "acknowledgedAt": nilZero(p.AcknowledgedAt)})
}

func (t *Toolset) ignore(ctx context.Context, in json.RawMessage) (string, error) {
	if err := refuseTriage(ctx, "ignore issues"); err != nil {
		return "", err
	}
	var a struct {
		Issue json.RawMessage `json:"issue"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	id, err := triage.ResolveIssueArg(t.Engine, a.Issue)
	if err != nil {
		return "", err
	}
	return t.decide(ctx, id, "ignore", time.Time{})
}

func (t *Toolset) addNote(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Issue json.RawMessage `json:"issue"`
		Text  string          `json:"text"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	id, err := triage.ResolveIssueArg(t.Engine, a.Issue)
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(a.Text)
	if text == "" || len(text) > maxNoteText {
		return "", errors.New("text: 1 to 8000 characters")
	}
	who := actor.From(ctx)
	if !agentName.MatchString(who) || who == "core" || who == "me" || who == "vault" {
		return "", errors.New("the caller's name cannot author a note: it must be lowercase letters, digits, - and _, not core, me or vault")
	}
	if err := t.Engine.AddNote(id, engine.EvAgentNote, who, triage.StripSecrets(text)); err != nil {
		return "", err
	}
	p, err := t.Engine.Issue(id)
	if err != nil {
		return "", err
	}
	return asJSON(map[string]any{"id": p.ID, "ref": p.Ref, "title": p.Title, "notes": len(p.Events)})
}
