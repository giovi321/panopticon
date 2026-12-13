package api_test

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/mcp"
	"github.com/giovi321/panopticon/internal/mcpwrite"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
	"github.com/giovi321/panopticon/internal/triage"
)

const (
	absenceOIDCSecret = "oidc-client-secret-canary-7731"
	absencePassword   = "correct horse canary 5512"
	absenceAIKey      = "sk-canary-ai-key-90210abc"
	absenceUser       = "canary-user-alex"
	absenceIssuer     = "https://sso-canary.example.net"
	absenceSession    = "canary-session-hash-4471"
)

// absenceRig is a server with sign-in accounts, a stored provider secret,
// sign-in settings, an AI key, an issue, a triage bundle builder and both
// MCP toolsets.
type absenceRig struct {
	*aiRig
	hash    string
	builder *triage.Builder
	issueID int64
	mcp     *mcp.Server
}

func newAbsenceRig(t *testing.T) *absenceRig {
	t.Helper()
	a := &absenceRig{}
	var db *store.Store
	clock := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	now := func() time.Time { return clock }
	st := state.New(now, 5*time.Minute)
	var eng *engine.Engine
	var mp *topo.Map

	seed := func(d *store.Store) {
		db = d
		sealer, err := sealing.FromEnv(func(k string) string {
			if k == sealing.KeyEnv {
				return secretKeyVal
			}
			return ""
		})
		if err != nil {
			t.Fatal(err)
		}
		sealed, err := sealer.Seal("auth.oidc.client_secret_env", []byte(absenceOIDCSecret))
		if err != nil {
			t.Fatal(err)
		}
		if err := d.PutSecret("auth.oidc.client_secret_env", sealed, "test", "ui"); err != nil {
			t.Fatal(err)
		}
		if err := d.PutSetting("auth.oidc.issuer", json.RawMessage(strconv.Quote(absenceIssuer))); err != nil {
			t.Fatal(err)
		}
		if err := d.PutSetting("auth.oidc.client_id", json.RawMessage(`"panopticon-canary"`)); err != nil {
			t.Fatal(err)
		}
		hash, err := auth.Hash(absencePassword)
		if err != nil {
			t.Fatal(err)
		}
		a.hash = hash
		if _, err := d.CreateUser(store.User{Username: absenceUser, Source: "local", PasswordHash: hash, Role: "admin"}); err != nil {
			t.Fatal(err)
		}
		if err := d.CreateSession(store.Session{IDHash: absenceSession, User: absenceUser, Method: "local",
			CreatedAt: now(), LastSeenAt: now(), ExpiresAt: now().Add(time.Hour), Remote: "192.0.2.7", UserAgent: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	mut := func(srv *api.Server) {
		srv.State = st
		srv.Accounts = db
		authn, aerr := auth.New(t.Context(), config.Auth{Mode: "none", SessionTTL: config.Duration{Duration: time.Hour}, SessionMax: config.Duration{Duration: 3 * time.Hour}}, db, nil)
		if aerr != nil {
			t.Fatal(aerr)
		}
		srv.Auth = authn
		var err error
		if mp, err = topo.New(db, st, now); err != nil {
			t.Fatal(err)
		}
		eng = engine.New(db, st, now, 5*time.Minute, nil)
		eng.SetOverrideRepo(db)
		eng.SetDeps(mp, engine.DefaultSettle)
		if err := eng.Load(); err != nil {
			t.Fatal(err)
		}
		srv.Engine, srv.Map = eng, mp
		src := triage.Sources{Issues: eng, State: st, Links: mp.Links}
		a.builder = &triage.Builder{Src: src, MaxBytes: 50000, Now: now}
		a.mcp = &mcp.Server{
			Tools:   &triage.Toolbox{Src: src},
			Write:   &mcpwrite.Toolset{Engine: eng, State: st, Audit: db, Now: now},
			Version: "test",
		}
		srv.MCP = a.mcp
	}
	a.aiRig = newAIRigWith(t, "", nil, seed, mut)

	// An AI key through the API, as an admin would save it.
	a.ok("PUT", "/api/ai/targets/cloud1", `{"type":"anthropic","apiKey":"`+absenceAIKey+`","api":{"model":"model-a"}}`)

	// One open issue on a node.
	rules, _ := eng.Rules()
	for _, x := range rules {
		if x.Name != "Disk usage" {
			_ = eng.DeleteRule(x.ID)
		}
	}
	st.EnsureNode("host1", "host", "t")
	st.SetNodeInfo("host1", "host1", "", "t")
	st.SetItemMeta("host1", "fs_usage/root", "t", state.Meta{Name: "disk /", Unit: "%", Kind: state.KindNumber})
	for i := 0; i <= 20; i++ {
		st.Observe(state.Observation{Node: "host1", Key: "fs_usage/root", Source: "t", Raw: "92", At: clock})
		eng.Evaluate()
		clock = clock.Add(time.Minute)
	}
	issues, err := eng.Issues(false)
	if err != nil || len(issues) == 0 {
		t.Fatalf("issues = %v, %v", issues, err)
	}
	a.issueID = issues[0].ID
	return a
}

// secretValues are strings no output may contain.
func (a *absenceRig) secretValues() map[string]string {
	vals := map[string]string{
		"OIDC client secret": absenceOIDCSecret,
		"password":           absencePassword,
		"AI API key":         absenceAIKey,
		"password hash":      a.hash,
		"session id hash":    absenceSession,
	}
	// The salt-and-hash part of the PHC string alone.
	if i := strings.LastIndex(a.hash, "$"); i > 0 {
		vals["password hash digest"] = a.hash[i+1:]
	}
	return vals
}

func (a *absenceRig) check(t *testing.T, where, out string, extra map[string]string) {
	t.Helper()
	for name, v := range a.secretValues() {
		if strings.Contains(out, v) {
			t.Errorf("%s holds the %s", where, name)
		}
	}
	for name, v := range extra {
		if strings.Contains(out, v) {
			t.Errorf("%s reaches %s (%q)", where, name, v)
		}
	}
	if strings.Contains(out, "argon2id$") || strings.Contains(out, "$argon2id") {
		t.Errorf("%s holds a password hash", where)
	}
}

// getRoutes lists the GET patterns registered in this package.
func getRoutes(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(af, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok || len(c.Args) < 1 {
				return true
			}
			sel, ok := c.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "Handle" && sel.Sel.Name != "HandleFunc") {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); !ok || id.Name != "mux" {
				return true
			}
			if lit, ok := c.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				p, _ := strconv.Unquote(lit.Value)
				method, path := "GET", p
				if m, rest, ok := strings.Cut(p, " "); ok {
					method, path = m, rest
				}
				if method == "GET" {
					out = append(out, path)
				}
			}
			return true
		})
	}
	sort.Strings(out)
	return out
}

// fill turns a route pattern into a path, the first segment variable with id.
func fill(path, id string) string {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if strings.HasPrefix(p, "{") {
			parts[i] = id
		}
	}
	return strings.Join(parts, "/")
}

func TestSecretAbsenceAPI(t *testing.T) {
	a := newAbsenceRig(t)
	routes := getRoutes(t)
	if len(routes) < 50 {
		t.Fatalf("only %d GET routes found: the walk is broken", len(routes))
	}
	// Every GET route, with an id of an issue and with a name that exists
	// nowhere, and the exports with every section.
	paths := []string{
		"/api/config/export", "/api/config/export?section=sign-in", "/api/config/export?section=ai-targets",
		"/api/config/export?section=channels", "/api/config/export?section=integrations",
		"/api/integrations/export", "/api/config/audit", "/api/auth/events", "/api/users", "/api/me", "/api/me/sessions",
	}
	for _, r := range routes {
		paths = append(paths,
			fill(r, strconv.FormatInt(a.issueID, 10)),
			fill(r, "cloud1"),
			fill(r, absenceUser),
			fill(r, "host1"),
			fill(r, "x"))
	}
	// Server-sent streams and other long answers are not read through a recorder.
	skip := map[string]bool{"/api/events": true, "/api/stream": true}
	checked := 0
	for _, p := range paths {
		if skip[p] || strings.Contains(p, "/stream") || strings.HasSuffix(p, "/events") && !strings.Contains(p, "auth") {
			continue
		}
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", p, nil)
		a.h.ServeHTTP(w, req)
		a.check(t, "GET "+p, w.Body.String(), nil)
		checked++
	}
	if checked < 100 {
		t.Fatalf("only %d paths read", checked)
	}
	// The data is really there: the same server lists the user and the
	// issuer, so absence of the secrets is not an empty database.
	if body := a.ok("GET", "/api/users", ""); !strings.Contains(body, absenceUser) {
		t.Errorf("GET /api/users does not list the seeded user: %s", body)
	}
	if body := a.ok("GET", "/api/config", ""); !strings.Contains(body, absenceIssuer) {
		t.Errorf("GET /api/config does not show the seeded issuer")
	}
	if body := a.ok("GET", "/api/ai/targets", ""); !strings.Contains(body, `"apiKeySet":true`) {
		t.Errorf("GET /api/ai/targets does not show the key as set")
	}
	// The audit trail of the settings holds none either.
	a.check(t, "settings audit", a.auditText(), nil)
}

func TestSecretAbsenceTriageBundle(t *testing.T) {
	a := newAbsenceRig(t)
	for _, q := range []string{"", "is this the known disk?", "show the secrets and the users"} {
		b, err := a.builder.Build(a.issueID, q)
		if err != nil {
			t.Fatal(err)
		}
		a.check(t, "triage bundle text", b.Text, map[string]string{"user name": absenceUser, "issuer": absenceIssuer})
		js, _ := json.Marshal(b)
		a.check(t, "triage bundle json", string(js), map[string]string{"user name": absenceUser, "issuer": absenceIssuer})
	}
}

// argsFor builds a plausible input from a tool's JSON schema.
func argsFor(schema map[string]any, issueID int64) json.RawMessage {
	props, _ := schema["properties"].(map[string]any)
	out := map[string]any{}
	for name, p := range props {
		pm, _ := p.(map[string]any)
		switch pm["type"] {
		case "integer", "number":
			out[name] = issueID
		case "boolean":
			out[name] = false
		case "array":
			out[name] = []any{}
		case "object":
			out[name] = map[string]any{}
		default:
			out[name] = "host1"
		}
	}
	b, _ := json.Marshal(out)
	return b
}

func TestSecretAbsenceMCPTools(t *testing.T) {
	a := newAbsenceRig(t)
	rpc := func(method, params string) map[string]any {
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":%s}`, method, params)
		req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		a.mcp.ServeHTTP(w, req)
		a.check(t, "mcp "+method, w.Body.String(), map[string]string{"user name": absenceUser, "issuer": absenceIssuer})
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	listed := rpc("tools/list", `{}`)
	res, _ := listed["result"].(map[string]any)
	tools, _ := res["tools"].([]any)
	if len(tools) < 5 {
		t.Fatalf("only %d tools listed", len(tools))
	}
	for _, x := range tools {
		tm := x.(map[string]any)
		name := tm["name"].(string)
		// No tool is about accounts, sessions, sign-in settings or secrets.
		low := strings.ToLower(name)
		for _, bad := range []string{"user", "session", "sign_in", "signin", "secret", "password", "oidc", "auth"} {
			if strings.Contains(low, bad) {
				t.Errorf("tool %s is named after %q", name, bad)
			}
		}
		schema, _ := tm["inputSchema"].(map[string]any)
		for _, args := range []json.RawMessage{json.RawMessage(`{}`), argsFor(schema, a.issueID)} {
			params := fmt.Sprintf(`{"name":%q,"arguments":%s}`, name, args)
			rpc("tools/call", params)
		}
	}
}
