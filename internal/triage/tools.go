package triage

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/disklayout"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/topo"
)

// Tool is one tool, shared by the Claude API target and the MCP server. A
// tool reads unless Write is set; the write tools live in their own toolset
// (internal/mcpwrite), so the read-only set stays reusable unchanged.
type Tool struct {
	Name        string
	Description string
	// Write marks a tool that changes something; Destructive one that
	// deletes or overwrites for good (its description starts with
	// "Destructive:"); Idempotent one whose repeat call changes nothing more.
	// They become the MCP annotations readOnlyHint (the opposite of Write),
	// destructiveHint and idempotentHint.
	Write       bool
	Destructive bool
	Idempotent  bool
	// Properties and Required make the JSON schema of the input object.
	Properties map[string]any
	Required   []string
	Run        func(ctx context.Context, input json.RawMessage) (string, error)
}

// Schema is the tool's input schema as a JSON object.
func (t Tool) Schema() map[string]any {
	props := t.Properties
	if props == nil {
		props = map[string]any{}
	}
	req := t.Required
	if req == nil {
		req = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": req, "additionalProperties": false}
}

// Toolbox holds the read-only tools over Panopticon's state and the vault
// copy. Nothing in it writes.
type Toolbox struct {
	Src   Sources
	Vault Vault
	// Reads holds further read-only tools, such as the history and listing
	// tools of internal/mcpread; nil adds none. Every tool of it must read
	// only: the Claude API target offers them in read mode.
	Reads ToolSource
}

const (
	maxToolOutput = 60000
	maxDocRead    = 50000
	maxSearchHits = 50
)

func decode(input json.RawMessage, v any) error {
	if len(input) == 0 || string(input) == "null" {
		input = json.RawMessage("{}")
	}
	dec := json.NewDecoder(strings.NewReader(string(input)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("input: %v", err)
	}
	return nil
}

func asJSON(v any) (string, error) {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return "", err
	}
	return clip(string(b), maxToolOutput), nil
}

// Tools lists the tools.
func (tb *Toolbox) Tools() []Tool {
	out := tb.coreTools()
	if tb.Reads != nil {
		out = append(out, tb.Reads.Tools()...)
	}
	return out
}

func (tb *Toolbox) coreTools() []Tool {
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	return []Tool{
		{
			Name:        "list_issues",
			Description: "List Panopticon issues, newest first: id, ref (pass it as issue to get_issue), title, severity, state, node, triage state. Open and snoozed ones only, unless all is true (then also ignored and resolved, latest 500).",
			Properties:  map[string]any{"all": map[string]any{"type": "boolean", "description": "Include ignored and resolved issues"}},
			Run:         tb.listIssues,
		},
		{
			Name:        "get_issue",
			Description: "One issue with its full thread of events (raised, worse, decisions, agent notes, recovered), its rule, its folded children and, when the notification gate decided on it, gate: its newest decision (notify or hold), the reason and the source.",
			Properties:  map[string]any{"issue": map[string]any{"type": "string", "description": IssueRefDoc}},
			Required:    []string{"issue"},
			Run:         tb.getIssue,
		},
		{
			Name:        "get_map",
			Description: "The hardware and software map: every node with kind, current state (up, down, stale, unknown) and vault doc path, and every link (from depends on to; type runs_on, powered_by, network_via, feeds, watches; failurePasses).",
			Run:         tb.getMap,
		},
		{
			Name:        "get_node",
			Description: "One map node: its fields and state, the links from and to it, and the last values of its items.",
			Properties:  map[string]any{"id": str("Node id, lowercase, for example orion")},
			Required:    []string{"id"},
			Run:         tb.getNode,
		},
		{
			Name:        "get_items",
			Description: "The last values of a node's items (metrics and states), with units, last seen time and attributes. Secrets are withheld.",
			Properties:  map[string]any{"node": str("Node id")},
			Required:    []string{"node"},
			Run:         tb.getItems,
		},
		{
			Name:        "read_doc",
			Description: "Read a markdown note of the homelab vault copy by its path relative to the vault, for example ops-notes/ORION.md or ops-notes/Issues/246 ORION disk.md. Long notes come in parts: pass offset (bytes) to read on. Lines that look like secrets are withheld.",
			Properties: map[string]any{
				"path":   str("Path relative to the vault, ending in .md"),
				"offset": map[string]any{"type": "integer", "description": "Byte offset to start at, default 0"},
			},
			Required: []string{"path"},
			Run:      tb.readDoc,
		},
		{
			Name:        "search_docs",
			Description: "Search the markdown notes of the homelab vault copy for a text, ignoring case. Returns up to 50 matching lines as path:line: text.",
			Properties:  map[string]any{"query": str("Text to look for, at least 2 characters")},
			Required:    []string{"query"},
			Run:         tb.searchDocs,
		},
		{
			Name:        "list_integrations",
			Description: "List the integration instances: id, type, name, enabled, managed by, health status and message, last poll time, last error, object counts (known external objects, with how many are active, in the inbox, gone or dismissed), and the item key prefix. Read only.",
			Run:         tb.listIntegrations,
		},
		{
			Name:        "get_integration",
			Description: "One integration instance: the list fields plus the health detail the Settings page shows, recent errors, object counts by state (active, inbox, gone, dismissed) and the config with secret fields shown as their reference names (env:NAME, file:NAME), never their values. Read only.",
			Properties:  map[string]any{"id": str("Integration instance id, as list_integrations gives it")},
			Required:    []string{"id"},
			Run:         tb.getIntegration,
		},
		{
			Name:        "get_storage_layout",
			Description: "Storage layout of the hosts. Without node: one summary per host (disks, stacks, mounts, worst disk score, stacks needing attention, as of). With node: that host's stacks (arrays, pools, volume groups, lone disks) with member disks, health scores, states, ZFS error counts, filesystems, mount points and links to guests and network mounts. Read only.",
			Properties:  map[string]any{"node": str("Node id, as list_issues or get_map gives it")},
			Run:         tb.getStorageLayout,
		},
	}
}

// StorageSource is what get_storage_layout reads: the disk layout tracker.
type StorageSource interface {
	Summaries() []disklayout.Summary
	Host(node string) (disklayout.Host, bool)
}

func (tb *Toolbox) getStorageLayout(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Node string `json:"node"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if tb.Src.Storage == nil {
		return "", fmt.Errorf("storage layouts are not available on this server")
	}
	if a.Node == "" {
		return asJSON(tb.Src.Storage.Summaries())
	}
	h, ok := tb.Src.Storage.Host(a.Node)
	if !ok {
		return "", fmt.Errorf("unknown node %q", a.Node)
	}
	return asJSON(h)
}

// Find returns the tool with the given name.
func (tb *Toolbox) Find(name string) (Tool, bool) {
	for _, t := range tb.Tools() {
		if t.Name == name {
			return t, true
		}
	}
	return Tool{}, false
}

// IssueRefDoc describes the issue argument of the issue tools.
const IssueRefDoc = "Issue reference: L27, or a vault number such as 256 or #256"

// ResolveIssueArg reads the issue argument of a tool call, a JSON string such
// as "L27", and resolves it to the local id.
func ResolveIssueArg(r interface{ Resolve(string) (int64, error) }, raw json.RawMessage) (int64, error) {
	var ref string
	if len(raw) == 0 || json.Unmarshal(raw, &ref) != nil {
		return 0, errors.New("issue must be a string such as L27")
	}
	return r.Resolve(ref)
}

type issueRow struct {
	ID       int64  `json:"id"`
	Ref      string `json:"ref"`
	Number   int    `json:"number"`
	Title    string `json:"title"`
	Severity string `json:"severity"`
	State    string `json:"state"`
	Node     string `json:"node"`
	Opened   string `json:"opened"`
	Triage   string `json:"triage"`
}

func (tb *Toolbox) listIssues(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		All bool `json:"all"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	ps, err := tb.Src.Issues.Issues(a.All)
	if err != nil {
		return "", err
	}
	rows := []issueRow{}
	for _, p := range ps {
		rows = append(rows, issueRow{ID: p.ID, Ref: p.Ref, Number: p.Number, Title: StripSecrets(p.Title), Severity: p.Severity, State: p.State, Node: p.Node,
			Opened: p.Opened.UTC().Format("2006-01-02T15:04:05Z"), Triage: p.Triage})
	}
	return asJSON(rows)
}

func (tb *Toolbox) getIssue(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Issue json.RawMessage `json:"issue"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	id, err := ResolveIssueArg(tb.Src.Issues, a.Issue)
	if err != nil {
		return "", err
	}
	p, err := tb.Src.Issues.Issue(id)
	if err != nil {
		return "", err
	}
	p.Title = StripSecrets(p.Title)
	for i := range p.Events {
		p.Events[i].Text = StripSecrets(p.Events[i].Text)
	}
	out := map[string]any{"issue": p}
	if r, ok := tb.Src.rule(p.RuleID); ok {
		out["rule"] = r
	}
	if tb.Src.Gate != nil {
		if g := tb.Src.Gate(id); g != nil {
			out["gate"] = g
		}
	}
	return asJSON(out)
}

type mapNode struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Kind  string   `json:"kind"`
	State string   `json:"state"`
	Doc   string   `json:"doc,omitempty"`
	Tags  []string `json:"tags,omitempty"`
}

func (tb *Toolbox) nodes() []state.Node {
	if tb.Src.State == nil {
		return nil
	}
	return tb.Src.State.Nodes()
}

func (tb *Toolbox) getMap(_ context.Context, in json.RawMessage) (string, error) {
	if err := decode(in, &struct{}{}); err != nil {
		return "", err
	}
	ns := []mapNode{}
	for _, n := range tb.nodes() {
		ns = append(ns, mapNode{ID: n.ID, Name: n.Name, Kind: n.Kind, State: tb.Src.State.NodeState(n), Doc: n.Doc, Tags: n.Tags})
	}
	ls := tb.Src.links()
	if ls == nil {
		ls = []topo.Link{}
	}
	return asJSON(map[string]any{"nodes": ns, "links": ls})
}

func (tb *Toolbox) getNode(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		ID string `json:"id"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if tb.Src.State == nil {
		return "", fmt.Errorf("no state")
	}
	v, ok := tb.Src.NodeView(a.ID)
	if !ok {
		return "", fmt.Errorf("node %q is not on the map; get_map lists the nodes", a.ID)
	}
	return asJSON(v)
}

// NodeView is one map node: its fields and state, the links from and to it
// and the last values of its items. get_node answers it, and so does
// GET /api/nodes/{id}. ok is false when the node is unknown.
func (s Sources) NodeView(id string) (map[string]any, bool) {
	if s.State == nil {
		return nil, false
	}
	n, ok := s.State.Node(id)
	if !ok {
		return nil, false
	}
	var from, to []topo.Link
	for _, l := range s.links() {
		if l.From == n.ID {
			from = append(from, l)
		}
		if l.To == n.ID {
			to = append(to, l)
		}
	}
	return map[string]any{
		"node":         n,
		"state":        s.State.NodeState(n),
		"dependsOn":    from,
		"dependedOnBy": to,
		"items":        s.itemInfos(n.ID),
	}, true
}

func (tb *Toolbox) items(node string) []ItemInfo { return tb.Src.itemInfos(node) }

func (s Sources) itemInfos(node string) []ItemInfo {
	out := []ItemInfo{}
	for _, it := range s.State.Items(node) {
		ii := ItemInfo{Node: it.Node, Key: it.Key, Name: it.Name, Value: StripSecrets(it.Value), Unit: it.Unit}
		if !it.Seen.IsZero() {
			ii.Seen = it.Seen.UTC().Format("2006-01-02T15:04:05Z")
		}
		if len(it.Attributes) > 0 {
			ii.Attributes = clip(StripJSONSecrets(it.Attributes), maxAttr)
		}
		out = append(out, ii)
	}
	return out
}

func (tb *Toolbox) getItems(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Node string `json:"node"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if tb.Src.State == nil {
		return "", fmt.Errorf("no state")
	}
	if _, ok := tb.Src.State.Node(a.Node); !ok {
		return "", fmt.Errorf("node %q is not on the map", a.Node)
	}
	return asJSON(tb.items(a.Node))
}

func (tb *Toolbox) readDoc(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Path   string `json:"path"`
		Offset int    `json:"offset"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	p, err := tb.Vault.abs(a.Path)
	if err != nil {
		return "", err
	}
	raw, err := tb.Vault.readFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("no note at %s; search_docs finds notes", a.Path)
		}
		return "", err
	}
	text := StripSecrets(string(raw))
	if a.Offset < 0 || a.Offset > len(text) {
		return "", fmt.Errorf("offset %d: the note has %d bytes", a.Offset, len(text))
	}
	part := text[a.Offset:]
	if len(part) > maxDocRead {
		part = clip(part, maxDocRead)
		part = strings.TrimSuffix(part, " [...]")
		return fmt.Sprintf("%s\n[part: bytes %d to %d of %d; read on with offset %d]", part, a.Offset, a.Offset+len(part), len(text), a.Offset+len(part)), nil
	}
	return part, nil
}

func (tb *Toolbox) searchDocs(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Query string `json:"query"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	q := strings.ToLower(strings.TrimSpace(a.Query))
	if len(q) < 2 {
		return "", fmt.Errorf("query: at least 2 characters")
	}
	if tb.Vault.VaultDir == "" {
		return "", fmt.Errorf("no vault copy is configured")
	}
	var hits []string
	var files []string
	err := filepath.WalkDir(tb.Vault.VaultDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if strings.HasPrefix(d.Name(), ".") && p != tb.Vault.VaultDir {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 && !tb.Vault.inside(p) {
			return nil
		}
		if !d.IsDir() && strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(files)
	for _, p := range files {
		f, err := tb.Vault.open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		n := 0
		for sc.Scan() {
			n++
			line := sc.Text()
			if strings.Contains(strings.ToLower(line), q) {
				hits = append(hits, fmt.Sprintf("%s:%d: %s", tb.Vault.rel(p), n, clip(StripSecrets(strings.TrimSpace(line)), 300)))
				if len(hits) >= maxSearchHits {
					break
				}
			}
		}
		f.Close()
		if len(hits) >= maxSearchHits {
			break
		}
	}
	if len(hits) == 0 {
		return "no matches", nil
	}
	return strings.Join(hits, "\n"), nil
}

// APITools offers the tools of Panopticon to an AI target of an API type: the
// read toolbox, and, when extra is set, the MCP write toolset. Every tool of
// extra is marked as a write tool, so the target's tool mode decides: off
// sends none, read only the toolbox, read-write both. A name already taken
// by a toolbox tool is not offered twice.
type APITools struct {
	Box   *Toolbox
	Extra ToolSource
}

func (a APITools) all() []Tool {
	var out []Tool
	seen := map[string]bool{}
	if a.Box != nil {
		for _, t := range a.Box.Tools() {
			seen[t.Name] = true
			out = append(out, t)
		}
	}
	if a.Extra != nil {
		for _, t := range a.Extra.Tools() {
			if !seen[t.Name] {
				t.Write = true
				out = append(out, t)
			}
		}
	}
	return out
}

// Tools implements ai.ToolSet.
func (a APITools) Tools() []ai.ToolDef {
	var out []ai.ToolDef
	for _, t := range a.all() {
		out = append(out, ai.ToolDef{Name: t.Name, Description: t.Description, Schema: t.Schema(), Write: t.Write})
	}
	return out
}

// Call implements ai.ToolSet.
func (a APITools) Call(ctx context.Context, name string, input json.RawMessage) (string, error) {
	for _, t := range a.all() {
		if t.Name == name {
			return t.Run(ctx, input)
		}
	}
	return "", fmt.Errorf("unknown tool %s", name)
}
