package api

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// routeClass is the role decision for one registered route.
type routeClass int

const (
	// read: any signed-in user, GET only.
	read routeClass = iota
	// write: admins only (viewers get 403).
	write
	// admin: admins only for every method, GET included.
	admin
	// selfWrite: viewers may write it too; it touches only the caller's own data.
	selfWrite
	// sender: like write, and a sender token reaches it too.
	sender
	// public: outside sign-in (health, ingest, webhook).
	public
	// mcpRoute: /mcp, reached by an MCP token or a non-viewer.
	mcpRoute
	// catchAll: the not-found and static handlers.
	catchAll
)

// routeDecisions has one line per route registered in this package. A new
// route fails TestEveryRouteHasARoleDecision until it is listed here.
var routeDecisions = map[string]routeClass{
	"/":                                               catchAll,
	"/api/":                                           catchAll,
	"/api/config/secrets-key/export":                  admin,
	"/mcp":                                            mcpRoute,
	"DELETE /api/ai/targets/{id}":                     admin,
	"DELETE /api/config/secrets/{name}":               admin,
	"GET /api/auth/oidc/test/{id}":                    admin,
	"POST /api/auth/oidc/test":                        admin,
	"DELETE /api/folders/{id}":                        write,
	"DELETE /api/checks/{node}/{id}/pause":            write,
	"DELETE /api/config/{key}":                        admin,
	"DELETE /api/dashboards/{id}":                     write,
	"DELETE /api/holds/{node}":                        write,
	"DELETE /api/integrations/{id}":                   write,
	"DELETE /api/maintenance/{id}":                    write,
	"DELETE /api/map/links/{id}":                      write,
	"DELETE /api/map/nodes/{id}":                      write,
	"DELETE /api/mcp/tokens/{id}":                     admin,
	"DELETE /api/nodes/{id}":                          write,
	"DELETE /api/rules/{id}":                          write,
	"DELETE /api/rules/{id}/overrides/{node}":         write,
	"GET /api/about":                                  read,
	"GET /api/agents/configs":                         read,
	"GET /api/agents/{node}/config":                   read,
	"GET /api/ai/targets":                             admin,
	"GET /api/ai/tasks/{task}":                        admin,
	"GET /api/bindings/entities":                      read,
	"GET /api/bindings/suggestions":                   read,
	"GET /api/channels":                               read,
	"GET /api/channels/events":                        read,
	"GET /api/channels/{id}/deliveries":               read,
	"GET /api/folders":                                read,
	"GET /api/checks":                                 read,
	"GET /api/checks/{node}/{id}":                     read,
	"GET /api/checks/{node}/{id}/beats":               read,
	"GET /api/checks/{node}/{id}/changes":             read,
	"GET /api/config":                                 admin,
	"GET /api/config/audit":                           admin,
	"GET /api/config/schema":                          admin,
	"GET /api/containers":                             read,
	"GET /api/dashboards":                             read,
	"GET /api/dashboards/{id}":                        read,
	"GET /api/dashboards/{id}/versions":               read,
	"GET /api/dashboards/{id}/versions/{n}":           read,
	"GET /api/data/stores":                            admin,
	"GET /api/disks":                                  read,
	"GET /api/disks/retired":                          read,
	"POST /api/disks/{component}/retire":              write,
	"GET /api/events":                                 read,
	"GET /api/gate/decisions":                         read,
	"GET /api/gate/decisions/{id}":                    read,
	"GET /api/health":                                 public,
	"GET /api/history/series":                         read,
	"GET /api/history/sources":                        read,
	"GET /api/holds":                                  read,
	"GET /api/hosts":                                  read,
	"GET /api/integration-secrets/{name}":             admin, // secret presence
	"GET /api/brokers":                                read,
	"PUT /api/brokers/default":                        write,
	"GET /api/integrations":                           read,
	"GET /api/integrations/secret-refs":               admin, // secret references
	"GET /api/integrations/types":                     read,
	"GET /api/integrations/{id}":                      read,
	"GET /api/integrations/{id}/discovered":           read,
	"GET /api/integrations/{id}/receipts":             read,
	"GET /api/issues":                                 read,
	"GET /api/issues/{ref}":                           read,
	"GET /api/issues/{ref}/deliveries":                read,
	"GET /api/items":                                  read,
	"GET /api/maintenance":                            read,
	"GET /api/maintenance/{id}":                       read,
	"GET /api/map":                                    read,
	"GET /api/map/nodes/{id}/bindings":                read,
	"GET /api/mcp/audit":                              read,
	"GET /api/mcp/tokens":                             admin,
	"GET /api/me":                                     read,
	"GET /api/me/sessions":                            read,
	"POST /api/gate/decisions/{id}/feedback":          write,
	"POST /api/me/password":                           selfWrite,
	"DELETE /api/me/sessions/{id}":                    selfWrite,
	"POST /api/me/sessions/revoke-all":                selfWrite,
	"GET /api/users":                                  admin,
	"POST /api/users":                                 admin,
	"PATCH /api/users/{id}":                           admin,
	"DELETE /api/users/{id}":                          admin,
	"POST /api/users/{id}/reset-password":             admin,
	"POST /api/users/{id}/revoke-sessions":            admin,
	"GET /api/auth/events":                            admin,
	"GET /api/nodes":                                  read,
	"GET /api/nodes/{id}":                             read,
	"GET /api/nodes/{id}/agent":                       read,
	"GET /api/prefs/{key}":                            read,
	"GET /api/smart/hosts":                            read,
	"GET /api/smart/reviews":                          read,
	"GET /api/smart/tests":                            read,
	"POST /api/smart/hosts/{node}/run":                write,
	"POST /api/smart/reviews":                         write,
	"GET /api/rules":                                  read,
	"GET /api/rules/{id}":                             read,
	"GET /api/settings/dashboard":                     read,
	"GET /api/settings/stacklight":                    read,
	"GET /api/stacklight":                             read,
	"GET /api/storage":                                read,
	"GET /api/storage/{node}":                         read,
	"GET /api/triage":                                 read,
	"GET /metrics":                                    read,
	"PATCH /api/dashboards/{id}":                      write,
	"PATCH /api/integrations/{id}":                    write,
	"PATCH /api/maintenance/{id}":                     write,
	"PATCH /api/map/links/{id}":                       write,
	"PATCH /api/map/nodes/{id}":                       write,
	"PATCH /api/rules/{id}":                           write,
	"POST /api/ai/targets/{id}/generate-key":          admin,
	"POST /api/ai/targets/{id}/pin":                   admin,
	"POST /api/ai/targets/{id}/test":                  admin,
	"POST /api/channels/{id}/test":                    write, // sends an outbound request; viewers are read only
	"PATCH /api/folders/{id}":                         write,
	"POST /api/folders":                               write,
	"PUT /api/folders/items":                          write,
	"POST /api/checks/test":                           write, // sends an outbound request; viewers are read only
	"POST /api/checks/{node}/{id}/pause":              write,
	"POST /api/config/restart":                        admin,
	"POST /api/dashboards":                            write,
	"POST /api/dashboards/{id}/reset":                 write,
	"POST /api/dashboards/{id}/versions/{n}/rollback": write,
	"POST /api/data/compact":                          admin,
	"POST /api/data/snapshot":                         admin,
	"POST /api/data/stores/{id}/apply-retention":      admin,
	"POST /api/ingest":                                public,
	"POST /api/integrations":                          write,
	"POST /api/integrations/catalog":                  write, // sends an outbound request; viewers are read only
	"POST /api/integrations/test":                     write, // sends an outbound request; viewers are read only
	"POST /api/integrations/{id}/bindings":            write,
	"POST /api/integrations/{id}/push":                sender,
	"POST /api/integrations/{id}/reload":              write,
	"POST /api/integrations/{id}/webhook":             public, // proves itself with the instance secret
	"POST /api/integrations/{id}/test":                write,  // sends an outbound request; viewers are read only
	"POST /api/issue-numbers":                         write,  // reserves a number for an editing flow; viewers are read only
	"POST /api/issues/{ref}/ack":                      write,
	"POST /api/issues/{ref}/decisions":                write,
	"POST /api/issues/{ref}/notes":                    write,
	"POST /api/issues/{ref}/triage":                   write,
	"POST /api/maintenance":                           write,
	"POST /api/maintenance/switch":                    sender,
	"POST /api/map/import":                            write,
	"POST /api/map/links":                             write,
	"POST /api/map/nodes":                             write,
	"POST /api/map/nodes/{id}/bindings/accept":        write,
	"POST /api/map/nodes/{id}/bindings/dismiss":       write,
	"POST /api/mcp/tokens":                            admin,
	"POST /api/nodes/{id}/refresh":                    write,
	"POST /api/rules":                                 write,
	"POST /api/rules/test":                            write, // dry run for an editing screen; viewers are read only
	"POST /api/rules/{id}/check":                      write, // dry run for an editing screen; viewers are read only
	"POST /api/rules/{id}/test":                       write, // dry run for an editing screen; viewers are read only
	"POST /api/stacklight/preview":                    write, // dry run for an editing screen; viewers are read only
	"PUT /api/ai/targets/{id}":                        admin,
	"PUT /api/ai/tasks/{task}":                        admin,
	"PUT /api/config/secrets/{name}":                  admin,
	"PUT /api/config/{section}":                       admin,
	"PUT /api/dashboards/{id}":                        write,
	"PUT /api/holds/{node}":                           write,
	"PUT /api/integration-secrets/{name}":             admin,
	"PUT /api/map/nodes/{id}/bindings":                write,
	"PUT /api/prefs/{key}":                            selfWrite,
	"PUT /api/rules/{id}/overrides/{node}":            write,
	"PUT /api/settings/dashboard":                     write,
	"PUT /api/settings/stacklight":                    write,
}

// registeredRoutes reads the patterns passed to mux.Handle and
// mux.HandleFunc in this package.
func registeredRoutes(t *testing.T) []string {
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
				out = append(out, p)
			}
			return true
		})
	}
	sort.Strings(out)
	return out
}

// concrete turns a pattern into a method and a path.
func concrete(pattern string) (string, string) {
	method, path := "GET", pattern
	if m, p, ok := strings.Cut(pattern, " "); ok {
		method, path = m, p
	}
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if strings.HasPrefix(p, "{") {
			parts[i] = "x"
		}
	}
	return method, strings.Join(parts, "/")
}

func TestEveryRouteHasARoleDecision(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range registeredRoutes(t) {
		seen[r] = true
		if _, ok := routeDecisions[r]; !ok {
			t.Errorf("route %q has no role decision: add it to routeDecisions", r)
		}
	}
	for r := range routeDecisions {
		if !seen[r] {
			t.Errorf("routeDecisions lists %q, which is not registered", r)
		}
	}
	if len(seen) < 100 {
		t.Fatalf("only %d routes found: the walk is broken", len(seen))
	}
}

var (
	viewerP = auth.Principal{Name: "sam", Role: "viewer", Method: "local"}
	adminP  = auth.Principal{Name: "alex", Role: "admin", Method: "local"}
	envP    = auth.Principal{Name: "ops", Role: "admin", Method: "env"}
	mcpP    = auth.Principal{Name: "agent1", Method: methodMCP}
	senderP = auth.Principal{Name: "sender:host1", Method: methodSender}
)

func TestRequireRoleByRoute(t *testing.T) {
	for pattern, class := range routeDecisions {
		method, path := concrete(pattern)
		switch class {
		case read:
			if !RequireRole(viewerP, method, path) {
				t.Errorf("viewer %s %s: want allowed", method, path)
			}
			if RequireRole(viewerP, "POST", path) {
				t.Errorf("viewer POST %s: want denied", path)
			}
		case selfWrite:
			if !RequireRole(viewerP, method, path) {
				t.Errorf("viewer %s %s: want allowed (own data)", method, path)
			}
		case write, sender, admin:
			if RequireRole(viewerP, method, path) {
				t.Errorf("viewer %s %s: want denied", method, path)
			}
			if class == admin && RequireRole(viewerP, "GET", path) {
				t.Errorf("viewer GET %s: want denied (admin-only path)", path)
			}
			if class != sender && RequireRole(senderP, method, path) {
				t.Errorf("sender token %s %s: want denied", method, path)
			}
		}
		if class == public || class == catchAll {
			continue
		}
		if !RequireRole(adminP, method, path) || !RequireRole(envP, method, path) {
			t.Errorf("admin %s %s: want allowed", method, path)
		}
		if class != mcpRoute && RequireRole(mcpP, method, path) {
			t.Errorf("mcp token %s %s: want denied", method, path)
		}
		if class == sender && !RequireRole(senderP, method, path) {
			t.Errorf("sender token %s %s: want allowed", method, path)
		}
	}
}

func TestRequireRoleRules(t *testing.T) {
	cases := []struct {
		name         string
		p            auth.Principal
		method, path string
		want         bool
	}{
		{"viewer reads hosts", viewerP, "GET", "/api/hosts", true},
		{"viewer cannot probe integration secrets", viewerP, "GET", "/api/integration-secrets/lab_token", false},
		{"admin probes integration secrets", adminP, "GET", "/api/integration-secrets/lab_token", true},
		{"viewer HEAD", viewerP, "HEAD", "/api/hosts", true},
		{"viewer reads me", viewerP, "GET", "/api/me", true},
		{"viewer reads own sessions", viewerP, "GET", "/api/me/sessions", true},
		{"viewer ends own session", viewerP, "DELETE", "/api/me/sessions/abc", true},
		{"viewer signs out everywhere", viewerP, "POST", "/api/me/sessions/revoke-all", true},
		{"viewer DELETE on the list", viewerP, "DELETE", "/api/me/sessions", false},
		{"viewer changes own password", viewerP, "POST", "/api/me/password", true},
		{"viewer PUT on password", viewerP, "PUT", "/api/me/password", false},
		{"viewer signs out", viewerP, "POST", "/auth/logout", true},
		{"viewer snooze-like write", viewerP, "POST", "/api/issues/x/decisions", false},
		{"viewer GET users", viewerP, "GET", "/api/users", false},
		{"viewer GET one user", viewerP, "GET", "/api/users/3", false},
		{"viewer GET config", viewerP, "GET", "/api/config", false},
		{"viewer GET config section", viewerP, "GET", "/api/config/network", false},
		{"viewer GET ai targets", viewerP, "GET", "/api/ai/targets", false},
		{"viewer GET data stores", viewerP, "GET", "/api/data/stores", false},
		{"viewer GET auth settings", viewerP, "GET", "/api/auth/settings", false},
		{"viewer GET mcp tokens", viewerP, "GET", "/api/mcp/tokens", false},
		{"viewer GET smart", viewerP, "GET", "/api/smart/x", true},
		{"viewer POST smart", viewerP, "POST", "/api/smart/x", false},
		{"admin POST smart", adminP, "POST", "/api/smart/x", true},
		{"similar prefix is not admin", viewerP, "GET", "/api/configs", true},
		{"admin writes users", adminP, "POST", "/api/users", true},
		{"env user is admin", envP, "DELETE", "/api/users/3", true},
		{"mcp token on /mcp", mcpP, "POST", "/mcp", true},
		{"mcp token on users", mcpP, "GET", "/api/users", false},
		{"mcp token on hosts", mcpP, "GET", "/api/hosts", false},
		{"sender token on switch", senderP, "POST", "/api/maintenance/switch", true},
		{"sender token on push", senderP, "POST", "/api/integrations/i1/push", true},
		{"sender token on metrics", senderP, "GET", "/metrics", true},
		{"sender token on users", senderP, "GET", "/api/users", false},
		{"no role no method", auth.Principal{Name: "x"}, "GET", "/api/hosts", false},
	}
	for _, c := range cases {
		if got := RequireRole(c.p, c.method, c.path); got != c.want {
			t.Errorf("%s: RequireRole(%s %s) = %v, want %v", c.name, c.method, c.path, got, c.want)
		}
	}
}

type prefsSpy struct{ user *string }

func (p prefsSpy) Pref(user, key string) (json.RawMessage, bool, error) { return nil, false, nil }
func (p prefsSpy) PutPref(user, key string, v json.RawMessage) error {
	*p.user = user
	return nil
}

// chainRig serves the real Handler with sign-in on and two local users.
type chainRig struct {
	h      http.Handler
	cookie map[string]*http.Cookie
}

func newChainRig(t *testing.T, mut func(*Server)) *chainRig {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cfg := config.Auth{SessionTTL: config.Duration{Duration: time.Hour}, SessionMax: config.Duration{Duration: 3 * time.Hour}}
	a, err := auth.New(t.Context(), cfg, db, nil)
	if err != nil {
		t.Fatal(err)
	}
	rig := &chainRig{cookie: map[string]*http.Cookie{}}
	for name, role := range map[string]string{"alex": "admin", "sam": "viewer"} {
		if _, err := db.CreateUser(store.User{Username: name, Source: "local", Role: role}); err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		if err := a.StartSession(w, httptest.NewRequest("POST", "/", nil), name, "local"); err != nil {
			t.Fatal(err)
		}
		rig.cookie[name] = w.Result().Cookies()[0]
	}
	now := time.Now
	srv := &Server{State: state.New(now, 5*time.Minute), Now: now, Auth: a}
	if mut != nil {
		mut(srv)
	}
	rig.h = srv.Handler()
	return rig
}

func (c *chainRig) do(user, method, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	if ck := c.cookie[user]; ck != nil {
		req.AddCookie(&http.Cookie{Name: ck.Name, Value: ck.Value})
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, req)
	return w
}

func TestViewerIsRefusedOnEveryWriteRoute(t *testing.T) {
	rig := newChainRig(t, nil)
	for pattern, class := range routeDecisions {
		method, path := concrete(pattern)
		if class == public || class == catchAll || class == mcpRoute || class == selfWrite || method == "GET" {
			continue
		}
		if w := rig.do("sam", method, path); w.Code != http.StatusForbidden {
			t.Errorf("viewer %s %s: status %d, want 403", method, path, w.Code)
		}
	}
}

func TestViewerAdminOnlyGetsAre403(t *testing.T) {
	rig := newChainRig(t, nil)
	for _, p := range []string{"/api/config", "/api/config/schema", "/api/config/audit", "/api/ai/targets", "/api/ai/tasks/triage", "/api/data/stores", "/api/mcp/tokens", "/api/users"} {
		if w := rig.do("sam", "GET", p); w.Code != http.StatusForbidden {
			t.Errorf("viewer GET %s: status %d, want 403", p, w.Code)
		}
	}
	if w := rig.do("sam", "GET", "/api/me"); w.Code != http.StatusOK {
		t.Errorf("viewer GET /api/me: status %d, want 200", w.Code)
	}
	if w := rig.do("sam", "GET", "/api/nodes"); w.Code != http.StatusOK {
		t.Errorf("viewer GET /api/nodes: status %d, want 200", w.Code)
	}
}

func TestViewerRefusedOnSnoozeIgnoreAsk(t *testing.T) {
	rig := newChainRig(t, nil)
	for _, p := range []string{"/api/issues/x/decisions", "/api/issues/x/ack", "/api/issues/x/triage"} {
		if w := rig.do("sam", "POST", p); w.Code != http.StatusForbidden {
			t.Errorf("viewer POST %s: status %d, want 403", p, w.Code)
		}
	}
}

func TestViewerSavesOwnPrefsOnly(t *testing.T) {
	var user string
	rig := newChainRig(t, func(s *Server) { s.Prefs = prefsSpy{&user} })
	if w := rig.do("sam", "PUT", "/api/prefs/storage.physical.columns"); w.Code != http.StatusNoContent && w.Code != http.StatusOK {
		t.Fatalf("viewer PUT prefs: status %d: %s", w.Code, w.Body.String())
	}
	if user != "sam" {
		t.Errorf("preference saved for %q, want the signed-in name", user)
	}
	for _, p := range []string{"/api/integrations/secret-refs"} {
		if w := rig.do("sam", "GET", p); w.Code != http.StatusForbidden {
			t.Errorf("viewer GET %s: status %d, want 403", p, w.Code)
		}
		if w := rig.do("alex", "GET", p); w.Code == http.StatusForbidden {
			t.Errorf("admin GET %s: refused", p)
		}
	}
}

func TestSecretsKeyExportIsAdminOnly(t *testing.T) {
	rig := newChainRig(t, nil)
	for _, m := range []string{"GET", "POST"} {
		if w := rig.do("sam", m, "/api/config/secrets-key/export"); w.Code != http.StatusForbidden {
			t.Errorf("viewer %s secrets-key/export: status %d, want 403", m, w.Code)
		}
	}
	// A bearer token is no sign-in outside /mcp: the sign-in layer answers 401
	// before the role guard is reached.
	req := httptest.NewRequest("POST", "/api/config/secrets-key/export", nil)
	req.Header.Set("Authorization", "Bearer pmcp_whatever")
	w := httptest.NewRecorder()
	rig.h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("token POST secrets-key/export: status %d, want 401", w.Code)
	}
}

func TestMCPTokenPrincipalGets401OnAdminRoutes(t *testing.T) {
	var reached bool
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true })
	for _, path := range []string{"/api/users", "/api/users/3", "/api/config", "/api/mcp/tokens", "/api/auth/settings", "/api/ai/targets"} {
		for _, m := range []string{"GET", "POST", "DELETE"} {
			req := httptest.NewRequest(m, path, nil)
			req = req.WithContext(auth.WithUser(req.Context(), &auth.User{Name: "agent1", Method: "token"}))
			w := httptest.NewRecorder()
			roleGuard(next).ServeHTTP(w, req)
			if w.Code != http.StatusUnauthorized {
				t.Errorf("mcp token %s %s: status %d, want 401", m, path, w.Code)
			}
		}
	}
	if reached {
		t.Fatal("an MCP token reached an admin route")
	}
	req := httptest.NewRequest("POST", "/mcp", nil)
	req = req.WithContext(auth.WithUser(req.Context(), &auth.User{Name: "agent1", Method: "token"}))
	roleGuard(next).ServeHTTP(httptest.NewRecorder(), req)
	if !reached {
		t.Fatal("an MCP token must reach /mcp")
	}
}

func TestSignInOffKeepsAnonymousAccess(t *testing.T) {
	var got []string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = append(got, r.Method+" "+r.URL.Path) })
	h := roleGuard(next)
	for _, c := range [][2]string{{"POST", "/api/rules"}, {"GET", "/api/config"}, {"POST", "/api/mcp/tokens"}, {"DELETE", "/api/users/3"}} {
		// Mode none: the middleware sets the anonymous user.
		req := httptest.NewRequest(c[0], c[1], nil)
		req = req.WithContext(auth.WithUser(req.Context(), &auth.User{Name: "local", Method: "none"}))
		h.ServeHTTP(httptest.NewRecorder(), req)
		// No sign-in layer at all: no identity, the guard stays out of the way.
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(c[0], c[1], nil))
	}
	if len(got) != 8 {
		t.Fatalf("reached %d of 8 requests: %v", len(got), got)
	}
}

func TestPublicPathsNeedNoRole(t *testing.T) {
	rig := newChainRig(t, nil)
	if w := rig.do("", "GET", "/api/health"); w.Code != http.StatusOK {
		t.Errorf("health: status %d", w.Code)
	}
	// The sign-in POST is outside the middleware; it must not be 403.
	if w := rig.do("", "POST", "/auth/sign-in"); w.Code == http.StatusForbidden {
		t.Errorf("sign-in: status %d", w.Code)
	}
}
