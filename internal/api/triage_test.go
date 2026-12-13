package api_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/mcp"
	"github.com/giovi321/panopticon/internal/triage"
)

type answerTarget struct{ question string }

func (a *answerTarget) Name() string { return "claudecode" }
func (a *answerTarget) Run(_ context.Context, req triage.Request) (triage.Answer, error) {
	a.question = req.Question
	return triage.Answer{Text: "known #212", CostUSD: 0.1}, nil
}

func withTriage(t *testing.T, authn *auth.Authenticator, targets ...triage.Target) (*rig, *triage.Service) {
	t.Helper()
	r := newRig(t, nil)
	now := func() time.Time { return r.now }
	src := triage.Sources{Issues: r.eng, State: r.st, Links: r.m.Links}
	svc := &triage.Service{Engine: r.eng, Store: r.db, MinInterval: 5 * time.Minute, Now: now,
		Builder: &triage.Builder{Src: src, MaxBytes: 50000, Now: now}}
	for _, tg := range targets {
		svc.Targets = append(svc.Targets, triage.TargetSpec{Target: tg, Timeout: time.Minute})
	}
	if _, err := r.db.TriageCursor(); err != nil {
		t.Fatal(err)
	}
	srv := &api.Server{State: r.st, Now: now, Engine: r.eng, DeleteNode: r.db.DeleteNode, Auth: authn, Map: r.m,
		Triage: svc, MCP: &mcp.Server{Tools: &triage.Toolbox{Src: src}}}
	r.h = srv.Handler()
	return r, svc
}

func TestAskTheAgent(t *testing.T) {
	tg := &answerTarget{}
	r, svc := withTriage(t, nil, tg)
	id := r.raise()
	ch, cancel := r.eng.Subscribe()
	defer cancel()

	w := r.do("POST", "/api/issues/L"+itoa(id)+"/triage", `{"question":"is the disk the known one?"}`)
	r.want(w, 202)
	p := decode[engine.Issue](t, w)
	if last := p.Events[len(p.Events)-1]; last.Kind != engine.EvTriageRequested || last.Who != "me" || !strings.Contains(last.Text, "is the disk the known one?") {
		t.Fatalf("request event %+v", last)
	}
	select {
	case <-ch: // the event stream (SSE) is told
	default:
		t.Fatal("no change signalled for the triage request")
	}
	if err := svc.Poll(); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	if tg.question != "is the disk the known one?" {
		t.Errorf("question %q", tg.question)
	}
	p = decode[engine.Issue](t, r.do("GET", "/api/issues/L"+itoa(id), ""))
	if p.Triage != engine.TriageAnswered {
		t.Errorf("triage %q", p.Triage)
	}
	last := p.Events[len(p.Events)-1]
	if last.Kind != engine.EvAgentNote || last.Who != "claudecode" || last.Text != "known #212" {
		t.Errorf("agent note %+v", last)
	}
	if spent, _, _ := r.db.SpendDay("2026-12-07", "claudecode"); spent != 0.1 {
		t.Errorf("spend %f", spent)
	}

	// Again at once: rate limited, with Retry-After.
	w = r.do("POST", "/api/issues/L"+itoa(id)+"/triage", ``)
	r.want(w, 429)
	if w.Header().Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
	r.now = r.now.Add(5 * time.Minute)
	r.want(r.do("POST", "/api/issues/L"+itoa(id)+"/triage", ``), 202)
	r.want(r.do("POST", "/api/issues/L999/triage", ``), 404)

	// A rule with triage off refuses.
	r.want(r.do("PATCH", "/api/rules/"+itoa(p.RuleID), `{"triage":"off"}`), 200)
	svc.Poll()
	svc.Wait()
	r.now = r.now.Add(10 * time.Minute)
	r.want(r.do("POST", "/api/issues/L"+itoa(id)+"/triage", ``), 409)
	r.want(r.do("PATCH", "/api/rules/"+itoa(p.RuleID), `{"triage":"sometimes"}`), 400)

	st := decode[triage.State](t, r.do("GET", "/api/triage", ""))
	if len(st.Targets) != 1 || st.Targets[0] != "claudecode" {
		t.Errorf("state %+v", st)
	}
}

func TestAgentNotesEndpoint(t *testing.T) {
	r, _ := withTriage(t, nil)
	id := r.raise()
	r.want(r.do("POST", "/api/issues/L"+itoa(id)+"/triage", ``), 503)
	w := r.do("POST", "/api/issues/L"+itoa(id)+"/notes", `{"who":"my-agent","text":"disk full; password: x"}`)
	r.want(w, 201)
	p := decode[engine.Issue](t, w)
	last := p.Events[len(p.Events)-1]
	if last.Kind != engine.EvAgentNote || last.Who != "my-agent" || strings.Contains(last.Text, "password") || p.Triage != engine.TriageAnswered {
		t.Errorf("note %+v, triage %s", last, p.Triage)
	}
	r.want(r.do("POST", "/api/issues/L"+itoa(id)+"/notes", `{"who":"core","text":"x"}`), 400)
	r.want(r.do("POST", "/api/issues/L"+itoa(id)+"/notes", `{"text":""}`), 400)
	r.want(r.do("POST", "/api/issues/L999/notes", `{"text":"x"}`), 404)
}

func TestMCPEndpoint(t *testing.T) {
	r, _ := withTriage(t, nil)
	r.raise()
	w := r.do("POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_issues","arguments":{}}}`)
	r.want(w, 200)
	if !strings.Contains(w.Body.String(), "orion") {
		t.Errorf("mcp: %s", w.Body.String())
	}
}

func TestTriageEndpointsSitBehindAuth(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse battery"), bcrypt.MinCost)
	a, err := auth.New(t.Context(), config.Auth{Basic: config.Basic{Users: []config.BasicUser{{Name: "alex", PasswordHash: string(hash)}}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := withTriage(t, a)
	for _, c := range [][2]string{{"POST", "/api/issues/1/triage"}, {"POST", "/api/issues/1/notes"}, {"GET", "/api/triage"}, {"POST", "/mcp"}} {
		if w := r.do(c[0], c[1], `{}`); w.Code != 401 {
			t.Errorf("%s %s without credentials: %d", c[0], c[1], w.Code)
		}
	}
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.SetBasicAuth("alex", "correct horse battery")
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Errorf("mcp with credentials: %d", w.Code)
	}
}
