package triage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/topo"
)

var t0 = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

type fakeIssues struct {
	ps    map[int64]engine.Issue
	rules []engine.Rule
}

func (f *fakeIssues) Issue(id int64) (engine.Issue, error) {
	p, ok := f.ps[id]
	if !ok {
		return engine.Issue{}, engine.ErrNotFound
	}
	p.Events = append([]engine.Event(nil), p.Events...)
	return p, nil
}

func (f *fakeIssues) Issues(all bool) ([]engine.Issue, error) {
	var out []engine.Issue
	for _, p := range f.ps {
		out = append(out, p)
	}
	return out, nil
}

func (f *fakeIssues) Rules() ([]engine.Rule, error) { return f.rules, nil }

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fixture: a vault copy, wren on orion, a RAID issue on orion.
func fixture(t *testing.T) (*Builder, *fakeIssues, Vault) {
	t.Helper()
	root := t.TempDir()
	docs := filepath.Join(root, "ops-notes")
	issues := filepath.Join(docs, "Issues")
	write(t, filepath.Join(docs, "ORION.md"), "# ORION\n\nHypervisor. md0 is RAID1.\nroot password: hunter2hunter2\nbackup key -----BEGIN OPENSSH PRIVATE KEY-----\nAAAA\n-----END OPENSSH PRIVATE KEY-----\nafter key\n")
	write(t, filepath.Join(docs, "WREN.md"), "# WREN\n\nHome Assistant VM.\n")
	write(t, filepath.Join(issues, "212 ORION md0 degraded.md"), "---\nhosts:\n  - ORION\nstatus: open\npriority: high\n---\n# 212\n\n## Current state\nDisk sdb flaky.\n")
	write(t, filepath.Join(issues, "150 ORION old fan.md"), "---\nhosts: [ORION]\nstatus: resolved\n---\nold\n")
	write(t, filepath.Join(issues, "220 KESTREL other.md"), "---\nhosts: [KESTREL]\nstatus: open\n---\nother host\n")
	write(t, filepath.Join(issues, "221 multi.md"), "---\nhosts: WORKBENCH, wren\nstatus: monitoring\n---\nmulti\n")

	st := state.New(func() time.Time { return t0 }, 5*time.Minute)
	st.PutNode(state.Node{ID: "orion", Name: "ORION", Kind: "host", Origin: state.OriginManual})
	st.PutNode(state.Node{ID: "wren", Name: "wren", Kind: "host", Origin: state.OriginManual, Doc: "ops-notes/WREN.md"})
	st.Observe(state.Observation{Node: "orion", Key: "md0/raid_failed_devices", Source: "mqtt", Raw: "1", At: t0})
	st.Observe(state.Observation{Node: "orion", Key: "fs_usage/root", Source: "mqtt", Raw: "40", At: t0})

	fp := &fakeIssues{
		ps: map[int64]engine.Issue{7: {ID: 7, Ref: "L7", Title: "ORION md0 failed devices", Severity: "critical", State: "open",
			Node: "orion", ItemKey: "md0/raid_failed_devices", RuleID: 4, Opened: t0, Triage: "idle",
			Events: []engine.Event{
				{At: t0, Kind: engine.EvRaised, Who: "core", Text: "Raised: [VALUE] > 0 held for 1m (now 1)"},
				{At: t0, Kind: engine.EvComment, Who: "me", Text: "token=sk-ant-abcdefghijklmnop"},
			}}},
		rules: []engine.Rule{{ID: 4, Name: "RAID failed devices", Type: "threshold", Selector: engine.Selector{Node: "*", Key: "*/raid_failed_devices"},
			Raise: "[VALUE] > 0", RaiseFor: "1m", Clear: "[VALUE] == 0", ClearFor: "5m", Severity: "critical", Triage: engine.TriageOnOpen}},
	}
	links := []topo.Link{{ID: 1, From: "wren", To: "orion", Type: "runs_on", FailurePasses: true}}
	v := Vault{VaultDir: root, DocsDir: docs, IssuesDir: issues}
	b := &Builder{Src: Sources{Issues: fp, State: st, Links: func() []topo.Link { return links }}, Vault: v, MaxBytes: 120000,
		Link: func(ref string) string { return channels.IssueLink("https://panopticon.example", ref) }, Now: func() time.Time { return t0 }}
	return b, fp, v
}

func fileStatus(bd *Bundle) map[string]string {
	m := map[string]string{}
	for _, f := range bd.Files {
		m[f.Path] = f.Status
	}
	return m
}

func TestBundleAssembly(t *testing.T) {
	b, _, _ := fixture(t)
	bd, err := b.Build(7, "is this #212?")
	if err != nil {
		t.Fatal(err)
	}
	files := fileStatus(bd)
	want := map[string]string{
		"ops-notes/ORION.md":                         FileIncluded, // vault-casing rule, no doc path
		"ops-notes/Issues/212 ORION md0 degraded.md": FileIncluded, // hosts list matches
		"ops-notes/Issues/221 multi.md":              FileIncluded, // comma list names the child
		"ops-notes/WREN.md":                          FileIncluded, // child's doc path
	}
	for p, s := range want {
		if files[p] != s {
			t.Errorf("%s: %q, want %q (files %v)", p, files[p], s, files)
		}
	}
	for _, p := range []string{"ops-notes/Issues/150 ORION old fan.md", "ops-notes/Issues/220 KESTREL other.md"} {
		if _, ok := files[p]; ok {
			t.Errorf("%s should not be in the bundle", p)
		}
	}
	// Priority: own note, then issues (newest first), then neighbours.
	if bd.Files[0].Path != "ops-notes/ORION.md" || !strings.Contains(bd.Files[1].Path, "221") || !strings.Contains(bd.Files[2].Path, "212") {
		t.Errorf("order: %+v", bd.Files)
	}
	if len(bd.Children) != 1 || bd.Children[0].ID != "wren" || bd.Children[0].Link != "wren runs_on orion" {
		t.Errorf("children %+v", bd.Children)
	}
	if len(bd.Items) != 1 || bd.Items[0].Key != "md0/raid_failed_devices" || bd.Items[0].Value != "1" {
		t.Errorf("items %+v", bd.Items)
	}
	for _, s := range []string{"## Rule: RAID failed devices", "Raise: [VALUE] > 0 for 1m", "is this #212?", "Disk sdb flaky", "## Files considered", "https://panopticon.example/#/issues/L7"} {
		if !strings.Contains(bd.Text, s) {
			t.Errorf("text lacks %q", s)
		}
	}
}

func TestBundleStripsSecrets(t *testing.T) {
	b, _, _ := fixture(t)
	bd, err := b.Build(7, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"hunter2", "sk-ant-abcdefghijklmnop", "AAAA", "BEGIN OPENSSH"} {
		if strings.Contains(bd.Text, s) {
			t.Errorf("secret %q leaked into the bundle", s)
		}
	}
	for _, s := range []string{WithheldLine, "[private key withheld]", "after key"} {
		if !strings.Contains(bd.Text, s) {
			t.Errorf("text lacks %q", s)
		}
	}
	if strings.Contains(bd.Issue.Events[1].Text, "sk-ant") {
		t.Error("event text in the bundle data not stripped")
	}
}

func TestBundleTruncation(t *testing.T) {
	b, _, v := fixture(t)
	big := strings.Repeat("a line of the hypervisor note that is long enough\n", 400) // about 20 kB
	write(t, filepath.Join(v.DocsDir, "ORION.md"), "# ORION\n"+big)
	b.MaxBytes = 12000
	bd, err := b.Build(7, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(bd.Text) > b.MaxBytes {
		t.Fatalf("bundle %d bytes over the cap %d", len(bd.Text), b.MaxBytes)
	}
	files := fileStatus(bd)
	if files["ops-notes/ORION.md"] != FileTruncated {
		t.Errorf("big note: %q, want truncated", files["ops-notes/ORION.md"])
	}
	for _, f := range bd.Files[1:] {
		if f.Status != FileOmitted {
			t.Errorf("%s: %s, want omitted once the cap is used", f.Path, f.Status)
		}
	}
	if !strings.Contains(bd.Text, "[truncated: ") || !strings.Contains(bd.Text, "ORION.md (note of orion): truncated") {
		t.Errorf("truncation not recorded:\n%s", bd.Text[len(bd.Text)-600:])
	}
}

func TestBundleMissingDocAndUnknownNode(t *testing.T) {
	b, fp, _ := fixture(t)
	p := fp.ps[7]
	p.Node = "ghost"
	fp.ps[7] = p
	bd, err := b.Build(7, "")
	if err != nil {
		t.Fatal(err)
	}
	if bd.Node != nil || !strings.Contains(bd.Text, "not on the map") {
		t.Errorf("unknown node: %+v", bd.Node)
	}
	if _, err := b.Build(99, ""); err == nil {
		t.Error("missing issue built")
	}
}

func TestStripSecrets(t *testing.T) {
	cases := map[string]string{
		"password: abc":                         WithheldLine,
		"API_KEY=xyz":                           WithheldLine,
		"- **Token**: abc":                      WithheldLine,
		"url https://user:pw@host/x":            "url https://" + WithheldValue + "@host/x",
		"key ghp_abcdefghijklmnopqrstuvwxyz123": "key " + WithheldValue,
		"Authorization: Bearer abc":             WithheldLine,
		"the password is kept in a file":        "the password is kept in a file",
	}
	for in, want := range cases {
		if got := StripSecrets(in); got != want {
			t.Errorf("StripSecrets(%q) = %q, want %q", in, got, want)
		}
	}
	got := StripJSONSecrets([]byte(`{"name":"x","api_key":"k","nested":{"password":"p","ok":"fine"}}`))
	if strings.Contains(got, `"k"`) || strings.Contains(got, `"p"`) || !strings.Contains(got, "fine") {
		t.Errorf("json: %s", got)
	}
}

func (f *fakeIssues) Resolve(ref string) (int64, error) {
	r, err := engine.ParseRef(ref)
	if err != nil || r.Local == 0 {
		return 0, engine.ErrInvalid
	}
	return r.Local, nil
}

func TestPayloadIssueFields(t *testing.T) {
	b, fp, _ := fixture(t)
	is := fp.ps[7]
	is.Ref, is.Number, is.Note = "#246", 246, "246 a.md"
	fp.ps[7] = is
	bd, err := b.Build(7, "")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(NewPayload(Request{Session: "s", Bundle: bd}, "", false))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	iss := m["issue"].(map[string]any)
	if iss["link"] != "https://panopticon.example/#/issues/246" {
		t.Errorf("issue link %v (bundle link %q)", iss["link"], bd.Link)
	}
	if iss["ref"] != "#246" || iss["number"] != float64(246) || iss["note"] != "246 a.md" {
		t.Errorf("issue %v", iss)
	}
	if _, ok := iss["problem"]; ok {
		t.Errorf("issue has a problem key: %v", iss)
	}
	if _, ok := m["problem"]; ok {
		t.Errorf("payload has a problem key")
	}
	t.Logf("issue JSON: %s", func() []byte { x, _ := json.Marshal(iss); return x }())
}

func TestBundleOwnNote(t *testing.T) {
	b, fp, _ := fixture(t)
	is := fp.ps[7]
	is.Ref, is.Number, is.Note = "#212", 212, "212 ORION md0 degraded.md"
	fp.ps[7] = is
	bd, err := b.Build(7, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(bd.Text, "- Own vault note: Issues/212 ORION md0 degraded.md\n") {
		t.Errorf("header lacks the own note:\n%s", bd.Text)
	}
	files := fileStatus(bd)
	if _, ok := files["ops-notes/Issues/212 ORION md0 degraded.md"]; ok {
		t.Errorf("own note is listed among the open notes: %v", files)
	}
	if files["ops-notes/Issues/221 multi.md"] != FileIncluded {
		t.Errorf("another open note is missing: %v", files)
	}
	// Without a note.
	b2, _, _ := fixture(t)
	bd2, err := b2.Build(7, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(bd2.Text, "- Own vault note: none yet\n") {
		t.Errorf("no-note header missing:\n%s", bd2.Text)
	}
}
