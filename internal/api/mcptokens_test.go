package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/ingest"
	"github.com/giovi321/panopticon/internal/maint"
	"github.com/giovi321/panopticon/internal/mcptoken"
)

// withMCPTokens builds a rig with the token service, a stub /mcp that
// answers with the user it sees, and the ingest sender "home-assistant".
func withMCPTokens(t *testing.T, authn *auth.Authenticator) *rig {
	t.Helper()
	r := newRig(t, nil)
	now := func() time.Time { return r.now }
	m := maint.New(r.db, r.st, now, nil, time.UTC, 2*time.Hour, nil)
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	wh := &ingest.Webhook{Tokens: map[string]string{haToken: "home-assistant"}, State: r.st, Now: now}
	stub := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		u := auth.UserFrom(req.Context())
		if u == nil {
			http.Error(w, "no user", 500)
			return
		}
		w.Write([]byte(u.Method + ":" + u.Name))
	})
	srv := &api.Server{State: r.st, Now: now, Engine: r.eng, DeleteNode: r.db.DeleteNode, Auth: authn, Map: r.m,
		Ingest: wh, Maint: m, SwitchSender: wh.Sender, MCP: stub,
		MCPTokens: &mcptoken.Service{Store: r.db, Now: now}}
	r.h = srv.Handler()
	return r
}

func basicAuth(t *testing.T) *auth.Authenticator {
	t.Helper()
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse battery"), bcrypt.MinCost)
	a, err := auth.New(t.Context(), config.Auth{Basic: config.Basic{Users: []config.BasicUser{{Name: "alex", PasswordHash: string(hash)}}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (r *rig) as(method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	} else {
		req.SetBasicAuth("alex", "correct horse battery")
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w
}

type tokenJSON struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Token      string `json:"token"`
	Prefix     string `json:"prefix"`
	CreatedBy  string `json:"createdBy"`
	LastUsedAt string `json:"lastUsedAt"`
}

func TestMCPTokenLifecycle(t *testing.T) {
	r := withMCPTokens(t, basicAuth(t))
	w := r.as("POST", "/api/mcp/tokens", "", `{"name":"claude-code"}`)
	r.want(w, 201)
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Error("creation answer is cacheable")
	}
	c := decode[tokenJSON](t, w)
	if !strings.HasPrefix(c.Token, "pnp_") || len(c.Token) < 4+43 || c.Name != "claude-code" || c.CreatedBy != "alex" || c.Prefix != c.Token[:8] {
		t.Fatalf("%+v", c)
	}
	// Bad and duplicate names.
	for _, b := range []string{`{"name":""}`, `{"name":"bad/name"}`, `{"name":"   "}`, `{"name":"` + strings.Repeat("a", 65) + `"}`, `{"name":"a","x":1}`} {
		if w := r.as("POST", "/api/mcp/tokens", "", b); w.Code != 400 {
			t.Errorf("%s: %d", b, w.Code)
		}
	}
	r.want(r.as("POST", "/api/mcp/tokens", "", `{"name":"claude-code"}`), 409)
	r.want(r.as("POST", "/api/mcp/tokens", "", `{"name":" Claude-Code "}`), 409)

	// The list never carries the token or the hash.
	w = r.as("GET", "/api/mcp/tokens", "", "")
	r.want(w, 200)
	if strings.Contains(w.Body.String(), c.Token) || strings.Contains(strings.ToLower(w.Body.String()), "hash") || strings.Contains(w.Body.String(), `"token"`) {
		t.Fatalf("list leaks: %s", w.Body.String())
	}
	list := decode[[]tokenJSON](t, w)
	if len(list) != 1 || list[0].Prefix != c.Prefix {
		t.Fatalf("%+v", list)
	}

	// Only the hash is stored.
	rows, err := r.db.MCPTokens()
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if rows[0].Hash != mcptoken.Hash(c.Token) || strings.Contains(rows[0].Hash, c.Token) || rows[0].Hash == c.Token {
		t.Fatalf("stored %q", rows[0].Hash)
	}

	r.want(r.as("GET", "/mcp", c.Token, ""), 200)
	r.want(r.as("DELETE", "/api/mcp/tokens/"+itoa(c.ID), "", ""), 204)
	w = r.as("GET", "/api/mcp/tokens", "", "")
	list = decode[[]tokenJSON](t, w)
	if len(list) != 0 {
		t.Fatalf("row not deleted: %+v", list)
	}
	w = r.as("GET", "/mcp", c.Token, "")
	r.want(w, 401)
	if w.Header().Get("WWW-Authenticate") != `Bearer realm="panopticon"` {
		t.Errorf("challenge %q", w.Header().Get("WWW-Authenticate"))
	}
	// The name is free again, with capitals and spaces.
	w = r.as("POST", "/api/mcp/tokens", "", `{"name":"  Claude Code.v2_x-1 "}`)
	r.want(w, 201)
	if n := decode[tokenJSON](t, w).Name; n != "Claude Code.v2_x-1" {
		t.Errorf("name %q", n)
	}
	r.want(r.as("DELETE", "/api/mcp/tokens/999", "", ""), 404)
	r.want(r.as("DELETE", "/api/mcp/tokens/x", "", ""), 400)
}

func TestMCPTokenBearerAccess(t *testing.T) {
	for _, authOn := range []bool{true, false} {
		var a *auth.Authenticator
		if authOn {
			a = basicAuth(t)
		}
		r := withMCPTokens(t, a)
		_, plain, err := (&mcptoken.Service{Store: r.db, Now: func() time.Time { return r.now }}).Create("triage", "alex")
		if err != nil {
			t.Fatal(err)
		}
		w := r.as("GET", "/mcp", plain, "")
		r.want(w, 200)
		if w.Body.String() != "token:triage" {
			t.Errorf("auth %v: user %q", authOn, w.Body.String())
		}
		r.want(r.as("GET", "/mcp", "pnp_unknown", ""), 401)
		r.want(r.as("GET", "/mcp", haToken, ""), 401) // a sender token is not an MCP token
		if !authOn {
			continue
		}
		// An MCP token reaches nothing but /mcp.
		for _, p := range []string{"/api/hosts", "/api/me", "/api/mcp/tokens", "/metrics", "/", "/api/maintenance"} {
			if w := r.as("GET", p, plain, ""); w.Code != 401 {
				t.Errorf("%s with an MCP token: %d", p, w.Code)
			}
		}
		for _, c := range []struct{ m, p, b string }{
			{"POST", "/api/mcp/tokens", `{"name":"x"}`},
			{"DELETE", "/api/mcp/tokens/1", ""},
			{"POST", "/api/maintenance/switch", `{"on":true}`},
		} {
			if w := r.as(c.m, c.p, plain, c.b); w.Code != 401 {
				t.Errorf("%s %s with an MCP token: %d", c.m, c.p, w.Code)
			}
		}
		if rows, _ := r.db.MCPTokens(); len(rows) != 1 {
			t.Errorf("a token managed tokens: %+v", rows)
		}
		// Sender tokens still work on their own paths, next to MCP tokens.
		w = r.as("POST", "/api/maintenance/switch", haToken, `{"on":true}`)
		r.want(w, 201)
		r.want(r.as("GET", "/metrics", haToken, ""), 200)
		r.want(r.as("GET", "/mcp", "", ""), 200) // basic auth still reaches /mcp
		if w := r.as("GET", "/mcp", "", ""); w.Body.String() != "basic:alex" {
			t.Errorf("basic user %q", w.Body.String())
		}
	}
}

func TestMCPTokenLastUsedThrottle(t *testing.T) {
	r := withMCPTokens(t, nil)
	svc := &mcptoken.Service{Store: r.db, Now: func() time.Time { return r.now }}
	tok, plain, err := svc.Create("triage", "alex")
	if err != nil {
		t.Fatal(err)
	}
	last := func() time.Time {
		rows, _ := r.db.MCPTokens()
		for _, x := range rows {
			if x.ID == tok.ID {
				return x.LastUsedAt
			}
		}
		return time.Time{}
	}
	if !last().IsZero() {
		t.Fatal("used before use")
	}
	start := r.now
	if _, ok := svc.Authenticate(plain); !ok {
		t.Fatal("refused")
	}
	if !last().Equal(start) {
		t.Fatalf("first use not recorded: %v", last())
	}
	// Within the minute no write; the clock advances through the wait.
	for _, d := range []time.Duration{10 * time.Second, 30 * time.Second, 59 * time.Second} {
		r.now = start.Add(d)
		svc.Authenticate(plain)
		if !last().Equal(start) {
			t.Fatalf("written after %v: %v", d, last())
		}
	}
	r.now = start.Add(time.Minute)
	svc.Authenticate(plain)
	if !last().Equal(start.Add(time.Minute)) {
		t.Fatalf("not written after a minute: %v", last())
	}
	// A deleted token fails and is not touched.
	if err := svc.Delete(tok.ID); err != nil {
		t.Fatal(err)
	}
	r.now = start.Add(5 * time.Minute)
	if _, ok := svc.Authenticate(plain); ok {
		t.Fatal("deleted token accepted")
	}
	if rows, _ := r.db.MCPTokens(); len(rows) != 0 {
		t.Fatalf("row kept after delete: %+v", rows)
	}
}
