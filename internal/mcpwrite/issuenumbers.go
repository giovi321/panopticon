package mcpwrite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/tracker"
	"github.com/giovi321/panopticon/internal/triage"
)

func (t *Toolset) issueNumberTools() []triage.Tool {
	if t.Reserve == nil {
		return nil
	}
	return []triage.Tool{{
		Name: "reserve_issue_number", Write: true,
		Description: "Reserve the next vault issue number for a note you are about to write in ops-notes/Issues, so Panopticon does not take it. " +
			"Pass seen, the highest number in your own copy of the folder. The number is held for 1 hour or until a file with it appears.",
		Properties: map[string]any{
			"seen": map[string]any{"type": "integer", "minimum": 0, "maximum": tracker.MaxSeen,
				"description": "The highest issue number in your own copy of the Issues folder; optional"},
		},
		Run: t.reserveIssueNumber,
	}}
}

func (t *Toolset) reserveIssueNumber(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Seen int `json:"seen"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.Seen < 0 || a.Seen > tracker.MaxSeen {
		return "", fmt.Errorf("seen must be between 0 and %d", tracker.MaxSeen)
	}
	who := actor.From(ctx)
	if who == triage.ActorName {
		return "", errors.New("triage does not write vault notes")
	}
	r, err := t.Reserve(who, a.Seen)
	if err != nil {
		return "", err
	}
	return asJSON(r)
}
