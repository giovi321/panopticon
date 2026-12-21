package triage

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/topo"
)

// Sources is what the bundle and the tools read: issues and rules from
// the engine, nodes and items from the state, links from the map.
type Sources struct {
	Issues interface {
		Resolve(ref string) (int64, error)
		Issue(id int64) (engine.Issue, error)
		Issues(all bool) ([]engine.Issue, error)
		Rules() ([]engine.Rule, error)
	}
	State *state.State
	Links func() []topo.Link
	// Integrations feeds the integration tools; nil leaves them answering
	// that integrations are not available.
	Integrations IntegrationSource
	// Storage feeds get_storage_layout; nil leaves it answering that storage
	// layouts are not available.
	Storage StorageSource
	// Gate returns the notification gate's newest decision on an issue (its
	// reason and source), or nil before the gate decided anything; get_issue
	// carries it as gate. nil leaves it out.
	Gate func(issueID int64) any
}

func (s Sources) links() []topo.Link {
	if s.Links == nil {
		return nil
	}
	return s.Links()
}

func (s Sources) rule(id int64) (engine.Rule, bool) {
	rs, err := s.Issues.Rules()
	if err != nil {
		return engine.Rule{}, false
	}
	for _, r := range rs {
		if r.ID == id {
			return r, true
		}
	}
	return engine.Rule{}, false
}

// Vault locates the read-only docs: VaultDir is the vault root that doc
// paths are relative to, DocsDir is ops-notes, IssuesDir its
// Issues folder.
type Vault struct {
	VaultDir  string
	DocsDir   string
	IssuesDir string
}

// rel is a file's path relative to the vault root, with forward slashes.
func (v Vault) rel(p string) string {
	if r, err := filepath.Rel(v.VaultDir, p); err == nil && !strings.HasPrefix(r, "..") {
		return filepath.ToSlash(r)
	}
	return filepath.ToSlash(p)
}

// abs resolves a vault-relative path, refusing anything outside the vault.
func (v Vault) abs(rel string) (string, error) {
	rel = strings.TrimSpace(strings.ReplaceAll(rel, "\\", "/"))
	if v.VaultDir == "" {
		return "", fmt.Errorf("no vault copy is configured")
	}
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, ":") {
		return "", fmt.Errorf("path %q: must be relative to the vault, for example ops-notes/ORION.md", rel)
	}
	for _, part := range strings.Split(rel, "/") {
		if part == ".." || part == "" || strings.HasPrefix(part, ".") {
			return "", fmt.Errorf("path %q: '..', empty and hidden parts are not allowed", rel)
		}
	}
	if !strings.HasSuffix(strings.ToLower(rel), ".md") {
		return "", fmt.Errorf("path %q: only markdown notes (.md) can be read", rel)
	}
	p := filepath.Join(v.VaultDir, filepath.FromSlash(rel))
	if real, err := filepath.EvalSymlinks(p); err == nil {
		root, rerr := filepath.EvalSymlinks(v.VaultDir)
		if rerr == nil && !strings.HasPrefix(real, root+string(filepath.Separator)) {
			return "", fmt.Errorf("path %q leaves the vault", rel)
		}
	}
	return p, nil
}

// rootRel is p relative to the vault root, refusing anything outside it.
func (v Vault) rootRel(p string) (string, error) {
	if v.VaultDir == "" {
		return "", fmt.Errorf("no vault copy is configured")
	}
	rel, err := filepath.Rel(v.VaultDir, p)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		warnOutsideVault(p, v.VaultDir)
		return "", fmt.Errorf("path %q is not inside the vault", p)
	}
	return rel, nil
}

var lastOutsideWarn atomic.Int64

// warnOutsideVault logs, at most once an hour, that a note folder lies outside
// vault_dir, so its notes are skipped.
func warnOutsideVault(p, vault string) {
	now := time.Now().Unix()
	last := lastOutsideWarn.Load()
	if now-last < 3600 || !lastOutsideWarn.CompareAndSwap(last, now) {
		return
	}
	slog.Warn("triage: a note lies outside triage.vault_dir and is skipped; docs_dir and issues_dir must sit inside vault_dir", "path", p, "vault_dir", vault)
}

// open opens a vault file through os.Root, which refuses a path or a symlink
// that leaves the vault, so there is no gap between the check and the read.
func (v Vault) open(p string) (*os.File, error) {
	rel, err := v.rootRel(p)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(v.VaultDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(rel)
}

// inside reports whether p is a file inside the vault, symlinks resolved
// within it.
func (v Vault) inside(p string) bool {
	f, err := v.open(p)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

// readFile reads a vault file unless it resolves to a path outside the vault.
func (v Vault) readFile(p string) ([]byte, error) {
	f, err := v.open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// docNames maps the lower-case names of the notes in DocsDir to their names.
func (v Vault) docNames() map[string]string {
	names := map[string]string{}
	ents, err := os.ReadDir(v.DocsDir)
	if err != nil {
		return names
	}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		if !v.inside(filepath.Join(v.DocsDir, e.Name())) {
			continue
		}
		base := strings.TrimSuffix(e.Name(), ".md")
		names[strings.ToLower(base)] = base
	}
	return names
}

// docOf is the vault note of a node and its display name: the node's doc
// path, else the note in DocsDir named like the node id ignoring case
// (the vault-casing rule of internal/tracker).
func (v Vault) docOf(n state.Node, names map[string]string) (abs, display string) {
	if n.Doc != "" {
		return filepath.Join(v.VaultDir, filepath.FromSlash(n.Doc)), strings.TrimSuffix(path.Base(n.Doc), ".md")
	}
	if f, ok := names[strings.ToLower(n.ID)]; ok && v.DocsDir != "" {
		return filepath.Join(v.DocsDir, f+".md"), f
	}
	if n.Name != "" {
		return "", n.Name
	}
	return "", n.ID
}

// NodeInfo is a node in the bundle.
type NodeInfo struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	State   string   `json:"state"`
	Doc     string   `json:"doc,omitempty"`
	Address string   `json:"address,omitempty"`
	Tags    []string `json:"tags,omitempty"`
	// Link names how this node relates to the issue's node, for parents
	// and children: "wren runs_on orion".
	Link string `json:"link,omitempty"`
}

// ItemInfo is an item's last value.
type ItemInfo struct {
	Node       string `json:"node"`
	Key        string `json:"key"`
	Name       string `json:"name,omitempty"`
	Value      string `json:"value"`
	Unit       string `json:"unit,omitempty"`
	Seen       string `json:"seen,omitempty"`
	Attributes string `json:"attributes,omitempty"`
}

// File statuses in the bundle's file list.
const (
	FileIncluded  = "included"
	FileTruncated = "truncated"
	FileOmitted   = "omitted"
	FileMissing   = "missing"
)

// File is a vault note the bundle considered.
type File struct {
	Path   string `json:"path"`
	Why    string `json:"why"`
	Status string `json:"status"`
	Bytes  int    `json:"bytes"`
	// Included is how many bytes went into the bundle.
	Included int `json:"included"`
	text     string
}

// Bundle is the context of one issue, the same for every target.
type Bundle struct {
	Issue    engine.Issue `json:"issue"`
	Rule     *engine.Rule `json:"rule,omitempty"`
	Link     string       `json:"link,omitempty"`
	Question string       `json:"question,omitempty"`
	Node     *NodeInfo    `json:"node,omitempty"`
	Parents  []NodeInfo   `json:"parents"`
	Children []NodeInfo   `json:"children"`
	Items    []ItemInfo   `json:"items"`
	Files    []File       `json:"files"`
	// Text is the bundle as markdown, within the size cap: what an agent reads.
	Text string `json:"-"`
}

// Builder assembles bundles.
type Builder struct {
	Src   Sources
	Vault Vault
	// MaxBytes caps Text. SetMaxBytes changes it later.
	MaxBytes int
	live     atomic.Int64
	// Link gives the issue's page in the UI.
	Link func(ref string) string
	Now  func() time.Time
}

const (
	maxEvents    = 60
	maxEventText = 1000
	maxItems     = 60
	maxAttr      = 2000
	minDocPart   = 3000
	fileListCost = 160 // bytes reserved per file for the file list
)

// SetMaxBytes changes the cap for the bundles that follow; a value of 0 or
// less keeps the one in force.
func (b *Builder) SetMaxBytes(n int) {
	if n > 0 {
		b.live.Store(int64(n))
	}
}

// Limit is the cap in force.
func (b *Builder) Limit() int {
	if n := int(b.live.Load()); n > 0 {
		return n
	}
	return b.MaxBytes
}

// Build assembles the bundle of an issue.
func (b *Builder) Build(id int64, question string) (*Bundle, error) {
	p, err := b.Src.Issues.Issue(id)
	if err != nil {
		return nil, err
	}
	p.Title = StripSecrets(p.Title)
	for i := range p.Events {
		p.Events[i].Text = StripSecrets(p.Events[i].Text)
	}
	bd := &Bundle{Issue: p, Question: strings.TrimSpace(question), Parents: []NodeInfo{}, Children: []NodeInfo{}, Items: []ItemInfo{}, Files: []File{}}
	if b.Link != nil {
		bd.Link = b.Link(p.Ref)
	}
	if r, ok := b.Src.rule(p.RuleID); ok {
		bd.Rule = &r
	}
	names := b.Vault.docNames()
	nodes := map[string]state.Node{}
	if b.Src.State != nil {
		for _, n := range b.Src.State.Nodes() {
			nodes[n.ID] = n
		}
	}
	info := func(n state.Node) NodeInfo {
		st := ""
		if b.Src.State != nil {
			st = b.Src.State.NodeState(n)
		}
		return NodeInfo{ID: n.ID, Name: n.Name, Kind: n.Kind, State: st, Doc: n.Doc, Address: n.Address, Tags: n.Tags}
	}
	var involved []state.Node
	if n, ok := nodes[p.Node]; ok {
		ni := info(n)
		bd.Node = &ni
		involved = append(involved, n)
	}
	links := b.Src.links()
	sort.Slice(links, func(i, j int) bool { return links[i].ID < links[j].ID })
	for _, l := range links {
		switch p.Node {
		case l.From:
			if n, ok := nodes[l.To]; ok {
				ni := info(n)
				ni.Link = fmt.Sprintf("%s %s %s", l.From, l.Type, l.To)
				bd.Parents = append(bd.Parents, ni)
				involved = append(involved, n)
			}
		case l.To:
			if n, ok := nodes[l.From]; ok {
				ni := info(n)
				ni.Link = fmt.Sprintf("%s %s %s", l.From, l.Type, l.To)
				bd.Children = append(bd.Children, ni)
				involved = append(involved, n)
			}
		}
	}
	if b.Src.State != nil && p.Node != "" {
		items := b.Src.State.Items(p.Node)
		for _, it := range items {
			if p.ItemKey != "" && it.Key != p.ItemKey {
				continue
			}
			if len(bd.Items) >= maxItems {
				break
			}
			ii := ItemInfo{Node: it.Node, Key: it.Key, Name: it.Name, Value: StripSecrets(it.Value), Unit: it.Unit}
			if !it.Seen.IsZero() {
				ii.Seen = it.Seen.UTC().Format(time.RFC3339)
			}
			if len(it.Attributes) > 0 {
				ii.Attributes = clip(StripJSONSecrets(it.Attributes), maxAttr)
			}
			bd.Items = append(bd.Items, ii)
		}
	}

	// Docs in order of priority: the issue node's note, open issue notes
	// naming an involved node, then the neighbours' notes.
	seen := map[string]bool{}
	add := func(abs, why string) {
		if abs == "" || seen[abs] {
			return
		}
		seen[abs] = true
		f := File{Path: b.Vault.rel(abs), Why: why}
		raw, err := b.Vault.readFile(abs)
		if err != nil {
			f.Status = FileMissing
		} else {
			f.text = StripSecrets(string(raw))
			f.Bytes = len(raw)
		}
		bd.Files = append(bd.Files, f)
	}
	hosts := map[string]bool{}
	for i, n := range involved {
		abs, display := b.Vault.docOf(n, names)
		for _, h := range []string{n.ID, n.Name, display} {
			if h != "" {
				hosts[strings.ToLower(h)] = true
			}
		}
		if i == 0 && bd.Node != nil {
			add(abs, "note of "+n.ID)
		}
	}
	for _, is := range b.openIssueNotes(hosts, bd.Issue.Note) {
		add(is.path, "open issue naming "+is.host)
	}
	for i, n := range involved {
		if i == 0 && bd.Node != nil {
			continue
		}
		abs, _ := b.Vault.docOf(n, names)
		add(abs, "note of "+n.ID)
	}

	bd.Text = b.render(bd)
	return bd, nil
}

type issueNote struct {
	path, host string
	number     int
}

var leadingNum = regexp.MustCompile(`^(\d+)\s`)

// openIssueNotes lists the issue notes whose status is not resolved and whose
// hosts frontmatter names one of hosts, newest number first.
func (b *Builder) openIssueNotes(hosts map[string]bool, own string) []issueNote {
	if b.Vault.IssuesDir == "" {
		return nil
	}
	ents, err := os.ReadDir(b.Vault.IssuesDir)
	if err != nil {
		return nil
	}
	var out []issueNote
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if own != "" && e.Name() == own {
			continue
		}
		p := filepath.Join(b.Vault.IssuesDir, e.Name())
		raw, err := b.Vault.readFile(p)
		if err != nil {
			continue
		}
		fm := frontmatter(string(raw))
		if fm == nil {
			continue
		}
		if st, _ := fm["status"].(string); strings.EqualFold(strings.TrimSpace(st), "resolved") {
			continue
		}
		for _, h := range listOf(fm["hosts"]) {
			if hosts[strings.ToLower(strings.TrimSpace(h))] {
				is := issueNote{path: p, host: h}
				if m := leadingNum.FindStringSubmatch(e.Name()); m != nil {
					is.number, _ = strconv.Atoi(m[1])
				}
				out = append(out, is)
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].number > out[j].number })
	return out
}

// frontmatter parses a note's YAML frontmatter, or returns nil.
func frontmatter(note string) map[string]any {
	note = strings.TrimPrefix(note, "\xef\xbb\xbf")
	if !strings.HasPrefix(note, "---") {
		return nil
	}
	rest := strings.SplitN(note, "\n", 2)
	if len(rest) < 2 {
		return nil
	}
	end := strings.Index(rest[1], "\n---")
	body := rest[1]
	if end >= 0 {
		body = rest[1][:end]
	} else if !strings.HasPrefix(body, "---") {
		return nil
	} else {
		body = ""
	}
	m := map[string]any{}
	if err := yaml.Unmarshal([]byte(body), &m); err != nil {
		return nil
	}
	return m
}

func listOf(v any) []string {
	switch x := v.(type) {
	case string:
		var out []string
		for _, s := range strings.Split(x, ",") {
			if s = strings.Trim(strings.TrimSpace(s), "[]\"'"); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		var out []string
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, strings.Trim(s, "[]\"' "))
			}
		}
		return out
	}
	return nil
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + " [...]"
}

// render writes the bundle as markdown within MaxBytes. The issue, the
// rule, the nodes and the items come first; the notes share what is left,
// in order, each whole when it fits, else its head when at least
// minDocPart bytes remain, else omitted. The file list ends the bundle.
func (b *Builder) render(bd *Bundle) string {
	var h strings.Builder
	p := bd.Issue
	fmt.Fprintf(&h, "# Panopticon issue %s: %s\n\n", p.Ref, StripSecrets(p.Title))
	fmt.Fprintf(&h, "- Severity: %s\n- State: %s\n- Node: %s\n", p.Severity, p.State, p.Node)
	if p.ItemKey != "" {
		fmt.Fprintf(&h, "- Item: %s\n", p.ItemKey)
	}
	if p.Root != "" && !strings.EqualFold(p.Root, p.Node) {
		fmt.Fprintf(&h, "- Root cause node: %s\n", p.Root)
	}
	if len(p.Children) > 0 {
		fmt.Fprintf(&h, "- Folded in (children whose failure is part of this issue): %s\n", strings.Join(p.Children, ", "))
	}
	fmt.Fprintf(&h, "- Opened: %s\n", p.Opened.UTC().Format(time.RFC3339))
	if !p.Resolved.IsZero() {
		fmt.Fprintf(&h, "- Resolved: %s\n", p.Resolved.UTC().Format(time.RFC3339))
	}
	if p.Note != "" {
		fmt.Fprintf(&h, "- Own vault note: Issues/%s\n", p.Note)
	} else {
		h.WriteString("- Own vault note: none yet\n")
	}
	if bd.Link != "" {
		fmt.Fprintf(&h, "- Link: %s\n", bd.Link)
	}
	if r := bd.Rule; r != nil {
		fmt.Fprintf(&h, "\n## Rule: %s\n\n- Type: %s\n- Selector: node %s, key %s", r.Name, r.Type, r.Selector.Node, r.Selector.Key)
		if len(r.Selector.Kinds) > 0 {
			fmt.Fprintf(&h, ", kind %s", strings.Join(r.Selector.Kinds, " or "))
		}
		h.WriteString("\n")
		if r.Raise != "" {
			fmt.Fprintf(&h, "- Raise: %s for %s\n- Clear: %s for %s\n", r.Raise, r.RaiseFor, r.Clear, r.ClearFor)
		} else {
			fmt.Fprintf(&h, "- Raise: node down or stale for %s\n- Clear: node up for %s\n", r.RaiseFor, r.ClearFor)
		}
		if r.Worse != "" {
			fmt.Fprintf(&h, "- Worse: %s\n", r.Worse)
		}
		fmt.Fprintf(&h, "- Severity: %s\n", r.Severity)
	}
	h.WriteString("\n## Events\n\n")
	evs := p.Events
	if len(evs) > maxEvents {
		fmt.Fprintf(&h, "(%d earlier events left out)\n", len(evs)-maxEvents)
		evs = evs[len(evs)-maxEvents:]
	}
	for _, e := range evs {
		fmt.Fprintf(&h, "- %s %s %s: %s\n", e.At.UTC().Format("2006-01-02 15:04:05Z"), e.Who, e.Kind,
			strings.Join(strings.Fields(clip(StripSecrets(e.Text), maxEventText)), " "))
	}
	h.WriteString("\n## Map\n\n")
	if bd.Node != nil {
		fmt.Fprintf(&h, "- Node %s\n", nodeLine(*bd.Node))
	} else {
		h.WriteString("- The issue's node is not on the map\n")
	}
	for _, n := range bd.Parents {
		fmt.Fprintf(&h, "- Depends on %s (%s)\n", nodeLine(n), n.Link)
	}
	for _, n := range bd.Children {
		fmt.Fprintf(&h, "- Depended on by %s (%s)\n", nodeLine(n), n.Link)
	}
	if len(bd.Items) > 0 {
		h.WriteString("\n## Last values\n\n")
		for _, it := range bd.Items {
			name := it.Key
			if it.Name != "" {
				name += " (" + it.Name + ")"
			}
			fmt.Fprintf(&h, "- %s %s: %s", it.Node, name, it.Value)
			if it.Unit != "" {
				fmt.Fprintf(&h, " %s", it.Unit)
			}
			if it.Seen != "" {
				fmt.Fprintf(&h, ", seen %s", it.Seen)
			}
			if it.Attributes != "" {
				fmt.Fprintf(&h, "\n  attributes: %s", it.Attributes)
			}
			h.WriteString("\n")
		}
	}
	if bd.Question != "" {
		fmt.Fprintf(&h, "\n## Question from the owner\n\n%s\n", clip(StripSecrets(bd.Question), 2000))
	}

	head := h.String()
	limit := b.Limit()
	budget := limit - len(head) - fileListCost*len(bd.Files) - 200
	var docs strings.Builder
	for i := range bd.Files {
		f := &bd.Files[i]
		if f.Status == FileMissing {
			continue
		}
		hdr := fmt.Sprintf("\n## File: %s\n\n", f.Path)
		need := len(hdr) + len(f.text) + 1
		switch {
		case need <= budget:
			docs.WriteString(hdr + f.text + "\n")
			f.Status, f.Included = FileIncluded, len(f.text)
			budget -= need
		case budget >= minDocPart:
			part := clip(f.text, budget-len(hdr)-120)
			if i := strings.LastIndex(part, "\n"); i > len(part)/2 {
				part = part[:i]
			}
			fmt.Fprintf(&docs, "%s%s\n[truncated: %d of %d bytes]\n", hdr, part, len(part), len(f.text))
			f.Status, f.Included = FileTruncated, len(part)
			budget = 0
		default:
			f.Status = FileOmitted
		}
		f.text = ""
	}
	var tail strings.Builder
	tail.WriteString("\n## Files considered\n\n")
	if len(bd.Files) == 0 {
		tail.WriteString("- none\n")
	}
	for _, f := range bd.Files {
		fmt.Fprintf(&tail, "- %s (%s): %s", f.Path, f.Why, f.Status)
		if f.Status == FileTruncated {
			fmt.Fprintf(&tail, ", %d of %d bytes", f.Included, f.Bytes)
		}
		tail.WriteString("\n")
	}
	out := head + docs.String() + tail.String()
	if len(out) > limit {
		out = clip(out, limit-10)
	}
	return out
}

func nodeLine(n NodeInfo) string {
	s := n.ID
	if n.Name != "" && n.Name != n.ID {
		s += " (" + n.Name + ")"
	}
	s += ", kind " + n.Kind
	if n.State != "" {
		s += ", state " + n.State
	}
	if n.Address != "" {
		s += ", address " + n.Address
	}
	if n.Doc != "" {
		s += ", doc " + n.Doc
	}
	return s
}
