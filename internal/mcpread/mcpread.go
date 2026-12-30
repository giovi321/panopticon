// Package mcpread is the second read toolset of the MCP server: tools that
// show what the HTTP API's read endpoints show (history series, issue
// deliveries, channels, maintenance windows, the integration inbox, the
// stack light, containers, disks and the build). Every tool calls the same
// function the HTTP handler does, through Views, which *api.Server
// implements. The tools are triage.Tool values that read only, so the MCP
// server and the Claude API triage target offer them next to the toolbox.
package mcpread

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/checks"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/triage"
)

// Views is what the tools read; *api.Server implements it.
type Views interface {
	Series(ctx context.Context, q api.SeriesQuery) (api.SeriesAnswer, error)
	IssueDeliveries(ref string) ([]channels.Record, error)
	Channels() []channels.Info
	MaintenanceWindows(id int64, active bool) (any, error)
	Discovered(id string) (any, error)
	StackLight() (any, error)
	ContainerList(node string) map[string]any
	Disks(host string) any
	CheckList(node, state string) any
	CheckDetail(ref string) (any, error)
	FolderList(screen string) (any, error)
	About() any
	Health(ctx context.Context) any
	GateDecisions(q api.GateQuery) ([]api.GateDecisionView, error)
}

// Toolset is the read tools over Views.
type Toolset struct{ Views Views }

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

// Tools lists the tools; none writes.
func (t *Toolset) Tools() []triage.Tool {
	if t == nil || t.Views == nil {
		return nil
	}
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	return []triage.Tool{
		{
			Name: "get_history",
			Description: "The history of one item (a node and a key, for example orion and cpu_usage, or item as node/key) over a span, downsampled to at most points values, each with min and max of its bucket. " +
				"Give from and to (RFC 3339), or for (a span such as 6h or 7d, ending at to or now); the default is the last 24 hours and the span is at most 14 days. Read only.",
			Properties: map[string]any{
				"node":   str("Node id, as get_map gives it"),
				"key":    str("Item key, as get_items gives it"),
				"item":   str("Alternative to node and key: the item id node/key"),
				"from":   str("Start, RFC 3339 with a zone"),
				"to":     str("End, RFC 3339 with a zone; default now"),
				"for":    str("Alternative to from: a span before to, such as 90m, 6h or 7d"),
				"points": map[string]any{"type": "integer", "minimum": 2, "maximum": 500, "description": "Most values to return, 2 to 500, default 240"},
				"source": str("auto (default), own, or the id of an integration that serves history"),
			},
			Run: t.getHistory,
		},
		{
			Name:        "list_issue_deliveries",
			Description: "The deliveries of an issue's events to the channels: channel, event, state, attempts and errors. Read only.",
			Properties:  map[string]any{"issue": str(triage.IssueRefDoc)},
			Required:    []string{"issue"},
			Run:         t.listIssueDeliveries,
		},
		{
			Name:        "list_channels",
			Description: "The notification channels: id, type, enabled, state and public settings. Secrets are not included. Read only.",
			Run:         t.listChannels,
		},
		{
			Name:        "list_maintenance_windows",
			Description: "The maintenance windows, newest first; with active set, only those in effect now; with id, that one window. Read only.",
			Properties: map[string]any{
				"id":     map[string]any{"type": "integer", "description": "Window id; omit to list"},
				"active": map[string]any{"type": "boolean", "description": "Only the windows in effect now"},
			},
			Run: t.listMaintenance,
		},
		{
			Name:        "get_integration_inbox",
			Description: "The external objects an integration instance knows, with their state (active, proposed in the inbox, gone, ignored) and the node each is bound to. Read only.",
			Properties:  map[string]any{"id": str("Integration instance id, as list_integrations gives it")},
			Required:    []string{"id"},
			Run:         t.getInbox,
		},
		{
			Name:        "get_stack_light",
			Description: "The stack light: the settings, the estate tower and the tower of each node. Read only.",
			Run:         t.getStackLight,
		},
		{
			Name:        "list_containers",
			Description: "The Docker containers per host: compose stacks with their containers, containers outside a stack, and the binding suggestions. With node, that host only. Read only.",
			Properties:  map[string]any{"node": str("Host node id")},
			Run:         t.listContainers,
		},
		{
			Name:        "list_disks",
			Description: "The physical disks of every host, worst score first, with SMART verdict and last self-test. With node, that host only. Read only.",
			Properties:  map[string]any{"node": str("Host node id")},
			Run:         t.listDisks,
		},
		{
			Name: "list_gate_decisions",
			Description: "The notification gate's decisions, newest first: for each event that would page, notify or hold, the reason, the source (ai, rule, fail-open, cap, paused, follow, late_review, max_hold, released), the issue, and the owner's verdicts. " +
				"Filter by decision, source, since (RFC 3339 or a span such as 24h or 7d), rule, issue, open (holds not replaced yet, on unresolved issues); before is the last id of the previous page. Read only.",
			Properties: map[string]any{
				"decision": map[string]any{"type": "string", "enum": []string{"notify", "hold", "attach"}, "description": "Only this decision"},
				"source":   str("Only this source"),
				"since":    str("Only decisions after this time: RFC 3339, or a span such as 24h or 7d"),
				"rule":     map[string]any{"type": "integer", "description": "Only this rule id"},
				"issue":    str(triage.IssueRefDoc),
				"open":     map[string]any{"type": "boolean", "description": "Only holds not replaced yet, on unresolved issues"},
				"before":   map[string]any{"type": "integer", "description": "Only decisions with a smaller id: the next page"},
				"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 500, "description": "Most rows, default 25"},
			},
			Run: t.listGateDecisions,
		},
		{
			Name:        "get_about",
			Description: "The build (version, commit, build date, mode, uptime, database size, snapshots) and the health status (database, MQTT, vault, ingest age, outbox, triage targets). Read only.",
			Run:         t.getAbout,
		},
		{
			Name:        "list_checks",
			Description: "The probe checks, down first: ref (node/id), type, target, state, pause, last result, uptime over 24h, 30d and 1y, and whether a rule pages for them. Read only.",
			Properties: map[string]any{
				"node":  str("Only the checks of this node id"),
				"state": map[string]any{"type": "string", "enum": []string{"down", "unknown", "up", "paused"}, "description": "Only the checks in this state"},
			},
			Run: t.listChecks,
		},
		{
			Name:        "get_check",
			Description: "One probe check: what list_checks gives for it, plus its last 20 beats (results, oldest first) and last 20 state changes (newest first). Read only.",
			Properties:  map[string]any{"ref": str("Check ref, node/id, as list_checks gives it")},
			Required:    []string{"ref"},
			Run:         t.getCheck,
		},
		{
			Name:        "list_folders",
			Description: "The folders of the Checks or Rules screen (id, parentId, name) and which folder each item is in (item ref to folder id). Read only.",
			Properties: map[string]any{
				"screen": map[string]any{"type": "string", "enum": []string{"checks", "rules"}, "description": "Which screen's folders"},
			},
			Required: []string{"screen"},
			Run:      t.listFolders,
		},
	}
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

func (t *Toolset) getHistory(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Node   string `json:"node"`
		Key    string `json:"key"`
		Item   string `json:"item"`
		From   string `json:"from"`
		To     string `json:"to"`
		For    string `json:"for"`
		Points int    `json:"points"`
		Source string `json:"source"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.Item != "" {
		if a.Node != "" || a.Key != "" {
			return "", errors.New("give item or node and key, not both")
		}
		n, k, ok := strings.Cut(a.Item, "/")
		if !ok || n == "" || k == "" {
			return "", errors.New("item must be node/key")
		}
		a.Node, a.Key = n, k
	}
	if a.Node == "" || a.Key == "" {
		return "", errors.New("node and key are required (or item)")
	}
	if a.From != "" && a.For != "" {
		return "", errors.New("give from or for, not both")
	}
	q := api.SeriesQuery{Nodes: []string{a.Node}, Keys: []string{a.Key}, From: a.From, To: a.To, Range: a.For, Source: a.Source}
	if a.Points != 0 {
		q.Points = strconv.Itoa(a.Points)
	}
	ans, err := t.Views.Series(ctx, q)
	if err != nil {
		return "", err
	}
	return asJSON(ans)
}

func (t *Toolset) listIssueDeliveries(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Issue json.RawMessage `json:"issue"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	var ref string
	if len(a.Issue) == 0 || json.Unmarshal(a.Issue, &ref) != nil {
		return "", errors.New("issue must be a string such as L27")
	}
	ds, err := t.Views.IssueDeliveries(ref)
	if err != nil {
		return "", err
	}
	return asJSON(ds)
}

func (t *Toolset) listChannels(_ context.Context, in json.RawMessage) (string, error) {
	if err := decode(in, &struct{}{}); err != nil {
		return "", err
	}
	return asJSON(t.Views.Channels())
}

func (t *Toolset) listMaintenance(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		ID     int64 `json:"id"`
		Active bool  `json:"active"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.ID < 0 {
		return "", errors.New("id must be a positive number")
	}
	v, err := t.Views.MaintenanceWindows(a.ID, a.Active)
	if err != nil {
		return "", err
	}
	return asJSON(v)
}

func (t *Toolset) getInbox(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		ID string `json:"id"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.ID == "" {
		return "", errors.New("id is required")
	}
	v, err := t.Views.Discovered(a.ID)
	if err != nil {
		return "", err
	}
	return asJSON(v)
}

func (t *Toolset) getStackLight(_ context.Context, in json.RawMessage) (string, error) {
	if err := decode(in, &struct{}{}); err != nil {
		return "", err
	}
	v, err := t.Views.StackLight()
	if err != nil {
		return "", err
	}
	return asJSON(v)
}

func (t *Toolset) listContainers(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Node string `json:"node"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	return asJSON(t.Views.ContainerList(a.Node))
}

func (t *Toolset) listDisks(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Node string `json:"node"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	return asJSON(t.Views.Disks(a.Node))
}

func (t *Toolset) listGateDecisions(_ context.Context, in json.RawMessage) (string, error) {
	var q api.GateQuery
	if err := decode(in, &q); err != nil {
		return "", err
	}
	if q.Limit == 0 {
		// A page that fits the tool output limit with its verdicts, so the
		// last id for before is never cut off.
		q.Limit = 25
	}
	ds, err := t.Views.GateDecisions(q)
	if err != nil {
		return "", err
	}
	return asJSON(ds)
}

func (t *Toolset) getAbout(ctx context.Context, in json.RawMessage) (string, error) {
	if err := decode(in, &struct{}{}); err != nil {
		return "", err
	}
	return asJSON(map[string]any{"about": t.Views.About(), "health": t.Views.Health(ctx)})
}

// checkRows is how many beats and state changes get_check gives.
const checkRows = 20

func (t *Toolset) listChecks(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Node  string `json:"node"`
		State string `json:"state"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	v := t.Views.CheckList(a.Node, a.State)
	rows, ok := v.([]checks.Row)
	if !ok {
		return "", fmt.Errorf("checks: unexpected answer %T", v)
	}
	type row struct {
		checks.Row
		Beats []checks.Beat `json:"beats,omitempty"` // hides Row.Beats; stays empty
	}
	out := make([]row, len(rows))
	for i, r := range rows {
		out[i] = row{Row: r}
	}
	return asJSON(out)
}

func (t *Toolset) getCheck(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Ref string `json:"ref"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.Ref == "" {
		return "", errors.New("ref is required")
	}
	v, err := t.Views.CheckDetail(a.Ref)
	if err != nil {
		return "", err
	}
	d, ok := v.(checks.Detail)
	if !ok {
		return "", fmt.Errorf("checks: unexpected answer %T", v)
	}
	// The latency buckets of the screen's chart are left out.
	d.Beats = d.Beats[max(0, len(d.Beats)-checkRows):]
	return asJSON(struct {
		checks.Row
		Changes []store.CheckChange `json:"changes"`
	}{d.Row, d.Changes[:min(len(d.Changes), checkRows)]})
}

func (t *Toolset) listFolders(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Screen string `json:"screen"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.Screen != "checks" && a.Screen != "rules" {
		return "", errors.New("screen must be checks or rules")
	}
	v, err := t.Views.FolderList(a.Screen)
	if err != nil {
		return "", err
	}
	return asJSON(v)
}
