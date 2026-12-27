// Package mcpwrite is the write toolset of the MCP server: the tools that
// design the Status dashboard, manage rules, mutes and node holds, and bind map nodes,
// next to the read-only toolbox of internal/triage. The tools are
// triage.Tool values, so the MCP server and the Claude API triage target can
// take the union of both sets.
//
// Every tool that writes records an audit row (who, which tool, with what
// arguments, ok or error), failed calls included; the actor is read from
// the context (internal/actor).
package mcpwrite

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/bindings"
	"github.com/giovi321/panopticon/internal/dashboard"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/maint"
	"github.com/giovi321/panopticon/internal/ruleops"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
	"github.com/giovi321/panopticon/internal/tracker"
	"github.com/giovi321/panopticon/internal/triage"
)

// Audit stores the audit rows; the SQLite store implements it.
type Audit interface {
	PutMCPAudit(store.MCPAuditRow) error
}

// Toolset holds the dependencies of the write tools. A tool whose
// dependency is nil is left out of the list, except the check tools.
type Toolset struct {
	Dashboards *dashboard.Service
	Rules      *ruleops.Ops
	// Engine lists rules and issues and applies snooze decisions.
	Engine   *engine.Engine
	State    *state.State
	Bindings *bindings.Service
	Audit    Audit
	// AfterDecision runs after an issue decision, as the HTTP path does
	// (the stack light acknowledgement); nil does nothing.
	AfterDecision func(issueID int64)
	// Acknowledge marks an issue seen as the ack endpoint does (it honours
	// the stack light's ackOnOpen); nil leaves ack_issue out.
	Acknowledge func(issueID int64) (engine.Issue, error)
	// Maint owns the maintenance windows; nil leaves the three maintenance
	// tools out.
	Maint *maint.Manager
	// Map owns manual nodes and links; nil leaves the map edit tools out.
	Map *topo.Map
	// Integrations owns the integration instances; nil leaves the inbox and
	// operation tools out.
	Integrations *integrations.Manager
	// Smart starts self-tests and reviews; nil leaves run_smart_test and
	// queue_smart_review out.
	Smart SmartOps
	// Disks marks disks removed; nil leaves retire_disk out.
	Disks DiskOps
	// Checks tests, pauses and resumes probe checks; nil makes the three
	// check tools answer that checks are off.
	Checks CheckOps
	// Reserve reserves a vault issue number for an actor; nil (no vault
	// channel) leaves reserve_issue_number out.
	Reserve func(actor string, seen int) (tracker.Reservation, error)
	// GateFeedback stores the owner's verdict on a notification gate
	// decision (api.Server.GateFeedback); nil leaves gate_feedback out.
	GateFeedback func(ctx context.Context, id int64, verdict, note, via string) (any, error)
	Now          func() time.Time
	Log          *slog.Logger
}

func (t *Toolset) now() time.Time {
	if t.Now != nil {
		return t.Now().UTC()
	}
	return time.Now().UTC()
}

// Tools lists the tools. The write tools come wrapped, so each call is
// audited.
func (t *Toolset) Tools() []triage.Tool {
	var all []triage.Tool
	all = append(all, t.dashboardTools()...)
	all = append(all, t.ruleTools()...)
	all = append(all, t.muteTools()...)
	all = append(all, t.holdTools()...)
	all = append(all, t.bindingTools()...)
	all = append(all, t.issueNumberTools()...)
	all = append(all, t.issueTools()...)
	all = append(all, t.maintenanceTools()...)
	all = append(all, t.mapEditTools()...)
	all = append(all, t.integrationTools()...)
	all = append(all, t.smartTools()...)
	all = append(all, t.diskTools()...)
	all = append(all, t.gateTools()...)
	all = append(all, t.checkTools()...)
	for i := range all {
		if all[i].Write {
			all[i] = t.audited(all[i])
		}
	}
	return all
}

// Find returns the tool of that name.
func (t *Toolset) Find(name string) (triage.Tool, bool) {
	for _, x := range t.Tools() {
		if x.Name == name {
			return x, true
		}
	}
	return triage.Tool{}, false
}

// audited wraps a write tool: after the call, its outcome goes to the
// audit table. When the row cannot be stored the answer says so, since the
// change has been made by then.
func (t *Toolset) audited(tool triage.Tool) triage.Tool {
	run := tool.Run
	tool.Run = func(ctx context.Context, input json.RawMessage) (string, error) {
		out, err := run(ctx, input)
		if t.Audit == nil {
			return out, err
		}
		row := store.MCPAuditRow{At: t.now(), Actor: actor.From(ctx), Tool: tool.Name, Arguments: compact(input), Outcome: "ok"}
		if err != nil {
			row.Outcome, row.Error = "error", err.Error()
		}
		if aerr := t.Audit.PutMCPAudit(row); aerr != nil {
			if t.Log != nil {
				t.Log.Error("mcp audit row not stored", "tool", tool.Name, "err", aerr)
			}
			note := "the audit row could not be stored: " + aerr.Error()
			if err != nil {
				return out, fmt.Errorf("%w (%s)", err, note)
			}
			return out + "\n(" + note + ")", nil
		}
		return out, err
	}
	return tool
}

// compact is the call's arguments as one line of JSON; the store cuts it to
// its limit.
func compact(in json.RawMessage) string {
	if len(bytes.TrimSpace(in)) == 0 {
		return ""
	}
	var b bytes.Buffer
	if json.Compact(&b, in) != nil {
		return string(in)
	}
	return b.String()
}

const maxToolOutput = 60000

func asJSON(v any) (string, error) {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return "", err
	}
	s := string(b)
	if len(s) > maxToolOutput {
		s = s[:maxToolOutput] + "\n...(cut: narrow the request)"
	}
	return s, nil
}

// decode reads a tool's arguments strictly: an unknown argument is an error.
func decode(input json.RawMessage, v any) error {
	if len(bytes.TrimSpace(input)) == 0 || string(input) == "null" {
		input = json.RawMessage("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("input: %v", err)
	}
	return nil
}

// untilArgs are the two ways to name an end time: an RFC 3339 time, or a
// span from now.
type untilArgs struct {
	Until string `json:"until"`
	For   string `json:"for"`
}

var untilProps = map[string]any{
	"until": map[string]any{"type": "string", "description": "End time, RFC 3339 with a zone, for example 2026-12-10T08:00:00Z"},
	"for":   map[string]any{"type": "string", "description": "Alternative to until: a span from now such as 90m, 6h or 3d (d is 24 hours). Give one of until and for"},
}

func (a untilArgs) resolve(now time.Time) (time.Time, error) {
	switch {
	case a.Until != "" && a.For != "":
		return time.Time{}, errors.New("give until or for, not both")
	case a.Until != "":
		u, err := time.Parse(time.RFC3339, a.Until)
		if err != nil {
			return time.Time{}, errors.New("until must be an RFC 3339 time, for example 2026-12-10T08:00:00Z")
		}
		return u, nil
	case a.For != "":
		d, err := parseSpan(a.For)
		if err != nil {
			return time.Time{}, err
		}
		return now.Add(d), nil
	}
	return time.Time{}, errors.New("until or for is required")
}

// parseSpan reads a Go duration, plus d for days.
func parseSpan(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if n, ok := strings.CutSuffix(s, "d"); ok {
		var days int
		if _, err := fmt.Sscanf(n, "%d", &days); err != nil || days <= 0 || fmt.Sprint(days) != n {
			return 0, fmt.Errorf("for %q: use a span such as 90m, 6h or 3d", s)
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("for %q: use a span such as 90m, 6h or 3d", s)
	}
	return d, nil
}
