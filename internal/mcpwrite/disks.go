package mcpwrite

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/diskretire"
	"github.com/giovi321/panopticon/internal/triage"
)

// DiskOps is what retire_disk calls; *api.Server implements it, the same
// code POST /api/disks/{component}/retire runs.
type DiskOps interface {
	RetireDisk(component, host, replacedBy, note, by string) (diskretire.Result, error)
}

func (t *Toolset) diskTools() []triage.Tool {
	if t.Disks == nil {
		return nil
	}
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	return []triage.Tool{{
		Name: "retire_disk", Write: true, Destructive: true,
		Description: "Destructive: mark a disk removed, as Disk removed does on the Storage screen. Its items leave Panopticon at once instead of after 48 h of silence, " +
			"its open and snoozed issues resolve with the note \"Disk removed by <you>; replaced by <serial>\", and the retirement is kept, with the replacement disk when one is named. " +
			"A retired disk that reports again comes back as a new disk. Refused for the triage agent.",
		Properties: map[string]any{
			"component":  str("Disk component of the removed disk, for example disk-abc123, as list_disks gives it"),
			"replacedBy": str("Disk component of the disk that replaced it, on the same host; leave out for none"),
			"note":       str("Why or what was done, at most 500 characters; added to the issue notes and the record"),
			"host":       str("Host node id; needed only when the component is on more than one host"),
		},
		Required: []string{"component"},
		Run:      t.retireDisk,
	}}
}

func (t *Toolset) retireDisk(ctx context.Context, in json.RawMessage) (string, error) {
	if err := refuseTriage(ctx, "retire disks"); err != nil {
		return "", err
	}
	var a struct {
		Component  string `json:"component"`
		ReplacedBy string `json:"replacedBy"`
		Note       string `json:"note"`
		Host       string `json:"host"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if strings.TrimSpace(a.Component) == "" {
		return "", errors.New("component is required")
	}
	res, err := t.Disks.RetireDisk(a.Component, a.Host, a.ReplacedBy, a.Note, actor.From(ctx))
	if err != nil {
		return "", err
	}
	return asJSON(res)
}
