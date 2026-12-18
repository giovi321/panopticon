package openobserve_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/openobserve"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

const (
	o2user = "panopticon"
	o2pass = "o2-secret-password-123"
	o2tok  = "dG9rZW4tc2VjcmV0LXZhbHVl"
)

var t0 = time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

// fakeO2 answers query_range for the org "lab" and echoes the credentials
// it was sent in its refusals, as a careless server might.
func fakeO2(t *testing.T, queries *[]string) *httptest.Server {
	var mu sync.Mutex
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte(o2user+":"+o2pass))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/lab/prometheus/api/v1/query_range" {
			http.NotFound(w, r)
			return
		}
		if a := r.Header.Get("Authorization"); a != basic && a != "Basic "+o2tok {
			http.Error(w, "Unauthorized "+a, http.StatusUnauthorized)
			return
		}
		q := r.URL.Query()
		mu.Lock()
		if queries != nil {
			*queries = append(*queries, q.Get("query"))
		}
		mu.Unlock()
		res := []map[string]any{}
		if q.Get("query") == "vector(1)" || strings.Contains(q.Get("query"), `instance="host1"`) {
			res = append(res, map[string]any{"metric": map[string]string{},
				"values": [][2]any{{float64(t0.Add(-2 * time.Minute).Unix()), "91.5"}, {float64(t0.Add(-time.Minute).Unix()), "NaN"}, {float64(t0.Unix()), "92"}}})
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": res}})
	}))
	t.Cleanup(srv.Close)
	return srv
}

type rigT struct {
	m    *integrations.Manager
	logs *syncBuf
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func rig(t *testing.T) *rigT {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	secrets := map[string]string{"PANOPTICON_INT_O2PASS": o2pass, "PANOPTICON_INT_O2TOK": o2tok, "PANOPTICON_INT_BAD": "wrong-" + o2pass}
	logs := &syncBuf{}
	m := integrations.New(integrations.Options{Repo: db, State: state.New(time.Now, 5*time.Minute),
		Log:     slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Secrets: &integrations.Secrets{Getenv: func(k string) string { return secrets[k] }}})
	ctx, cancel := context.WithCancel(context.Background())
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		m.Wait()
	})
	return &rigT{m: m, logs: logs}
}

func entries(rows ...[2]string) []any {
	var out []any
	for _, r := range rows {
		out = append(out, map[string]any{"key": r[0], "query": r[1]})
	}
	return out
}

func cfg(url string, extra integrations.Config) integrations.Config {
	c := integrations.Config{
		"url": url, "org": "lab", "stream": "cpu", "user": o2user, "password": "env:PANOPTICON_INT_O2PASS",
		"allow_networks": []any{"127.0.0.0/8"},
		"map":            entries([2]string{"cpu/*", `{stream}{instance="{node}",cpu="{match}"}`}),
	}
	for k, v := range extra {
		if v == nil {
			delete(c, k)
			continue
		}
		c[k] = v
	}
	return c
}

func TestSchema(t *testing.T) {
	ty, ok := integrations.Lookup(openobserve.ID)
	if !ok {
		t.Fatal("type not registered")
	}
	mf := ty.Manifest()
	if !mf.NoObjects || mf.Mode != integrations.ModePoll || len(mf.Capabilities) != 1 || mf.Capabilities[0] != integrations.CapHistory {
		t.Fatalf("manifest %+v", mf)
	}
	keys := map[string]integrations.Field{}
	for _, f := range integrations.FullSchema(ty).Fields {
		keys[f.Key] = f
	}
	for _, k := range []string{openobserve.FURL, openobserve.FOrg, openobserve.FStream, openobserve.FUser, openobserve.FPassword,
		openobserve.FToken, openobserve.FStep, openobserve.FTimeout, openobserve.FMap, integrations.FieldAllowNetworks} {
		if _, ok := keys[k]; !ok {
			t.Errorf("%s missing", k)
		}
	}
	for _, k := range []string{integrations.FieldAutoAdd, integrations.FieldMerge, integrations.FieldForgetAfter} {
		if _, ok := keys[k]; ok {
			t.Errorf("%s offered", k)
		}
	}
	if keys[openobserve.FMap].Widget != "openobserve-map" || keys[openobserve.FOrg].Default != "default" ||
		keys[openobserve.FStep].Default != "1m" || keys[openobserve.FTimeout].Default != "15s" {
		t.Errorf("fields %+v", keys)
	}
}

func TestValidate(t *testing.T) {
	r := rig(t)
	off := false
	base := func(extra integrations.Config) integrations.Config { return cfg("http://host1:5080", extra) }
	bad := map[string]struct {
		c    integrations.Config
		want string
	}{
		"no login":      {base(integrations.Config{"user": nil, "password": nil}), "config.token"},
		"both":          {base(integrations.Config{"token": "env:PANOPTICON_INT_O2TOK"}), "not both"},
		"user only":     {base(integrations.Config{"password": nil}), "config.password"},
		"password only": {base(integrations.Config{"user": nil}), "config.user"},
		"step":          {base(integrations.Config{"step": "500ms"}), "config.step: at least 1s"},
		"timeout":       {base(integrations.Config{"timeout": "0s"}), "config.timeout: at least 1s"},
		"no map":        {base(integrations.Config{"map": nil}), "config.map"},
		"empty map":     {base(integrations.Config{"map": []any{}}), "config.map"},
		"query": {base(integrations.Config{"map": entries([2]string{"a/*", "up"}, [2]string{"b/*", "up"}, [2]string{"c/*", ""})}),
			"config.map[2].query: is required"},
		"key":    {base(integrations.Config{"map": entries([2]string{"", "up"})}), "config.map[0].key: is required"},
		"scheme": {base(integrations.Config{"url": "ftp://host1"}), "config.url"},
		"shape":  {base(integrations.Config{"map": []any{"cpu"}}), "config.map[0]"},
	}
	for name, tc := range bad {
		_, err := r.m.Create(integrations.Input{Type: openobserve.ID, Enabled: &off, Config: tc.c}, "t")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
	v, err := r.m.Create(integrations.Input{ID: "o2", Type: openobserve.ID, Enabled: &off, Config: base(integrations.Config{"org": nil, "stream": nil})}, "t")
	if err != nil {
		t.Fatal(err)
	}
	if v.Config.String("org") != "default" || v.Config.String("step") != "1m" || v.Config.String("timeout") != "15s" {
		t.Errorf("defaults %+v", v.Config)
	}
	if _, err := r.m.Create(integrations.Input{ID: "o2tok", Type: openobserve.ID, Enabled: &off,
		Config: base(integrations.Config{"user": nil, "password": nil, "token": "env:PANOPTICON_INT_O2TOK"})}, "t"); err != nil {
		t.Errorf("token login: %v", err)
	}
}

func TestTestInWords(t *testing.T) {
	r := rig(t)
	srv := fakeO2(t, nil)
	ctx := context.Background()
	res, err := r.m.Test(ctx, integrations.Input{Type: openobserve.ID, Config: cfg(srv.URL, nil)}, "k")
	if err != nil || !res.OK || !strings.Contains(res.Summary, "accepted the login") {
		t.Fatalf("reachable: %+v %v", res, err)
	}
	res, err = r.m.Test(ctx, integrations.Input{Type: openobserve.ID,
		Config: cfg(srv.URL, integrations.Config{"password": "env:PANOPTICON_INT_BAD"})}, "k2")
	if err != nil || res.OK || !strings.Contains(res.Summary, "refused the login (HTTP 401)") {
		t.Fatalf("login: %+v %v", res, err)
	}
	for _, s := range []string{o2pass, o2tok, "wrong-" + o2pass, base64.StdEncoding.EncodeToString([]byte(o2user + ":wrong-" + o2pass))} {
		if strings.Contains(res.Summary, s) {
			t.Errorf("credential in answer: %s", res.Summary)
		}
	}
	// Loopback is not in network.allow unless the instance lists it.
	res, err = r.m.Test(ctx, integrations.Input{Type: openobserve.ID, Config: cfg(srv.URL, integrations.Config{"allow_networks": nil})}, "k3")
	if err != nil || res.OK || !strings.Contains(res.Summary, "network.allow") {
		t.Fatalf("allow: %+v %v", res, err)
	}
	// Nothing listens.
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	res, _ = r.m.Test(ctx, integrations.Input{Type: openobserve.ID, Config: cfg(dead.URL, nil)}, "k4")
	if res.OK || !strings.Contains(res.Summary, "Cannot reach") {
		t.Fatalf("down: %+v", res)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func history(t *testing.T, r *rigT) integrations.HistorySource {
	t.Helper()
	var h integrations.HistorySource
	eventually(t, "history source", func() bool {
		if l := r.m.Histories(openobserve.ID); len(l) == 1 {
			h = l[0]
			return true
		}
		return false
	})
	return h
}

func TestHistorySource(t *testing.T) {
	var queries []string
	srv := fakeO2(t, &queries)
	r := rig(t)
	if _, err := r.m.Create(integrations.Input{ID: "o2", Type: openobserve.ID, Config: cfg(srv.URL, nil)}, "t"); err != nil {
		t.Fatal(err)
	}
	h := history(t, r)
	pts, err := h.History(context.Background(), integrations.ItemRef{Node: "host1", Key: "cpu/0"}, t0.Add(-time.Hour), t0)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 2 || pts[0].Value != 91.5 || pts[1].Value != 92 {
		t.Fatalf("points %+v", pts)
	}
	ref, ok := h.(interface {
		HistoryRef(integrations.ItemRef) string
	})
	if !ok {
		t.Fatal("no HistoryRef")
	}
	if got := ref.HistoryRef(integrations.ItemRef{Node: "host1", Key: "cpu/0"}); got != `cpu{instance="host1",cpu="0"}` {
		t.Errorf("ref %q", got)
	}
	if got := ref.HistoryRef(integrations.ItemRef{Node: "host1", Key: "mem"}); got != "" {
		t.Errorf("unmapped ref %q", got)
	}
	_, err = h.History(context.Background(), integrations.ItemRef{Node: "host1", Key: "mem"}, t0.Add(-time.Hour), t0)
	if !errors.Is(err, integrations.ErrNoHistory) || !strings.Contains(err.Error(), "has no query mapped for this key") {
		t.Errorf("unmapped: %v", err)
	}
	_, err = h.History(context.Background(), integrations.ItemRef{Node: "host2", Key: "cpu/0"}, t0.Add(-time.Hour), t0)
	if !errors.Is(err, integrations.ErrNoHistory) {
		t.Errorf("empty answer: %v", err)
	}
}

// A good check makes the instance connected; a refused login is its last
// error, in words, without the credentials; nothing is logged with them.
func TestHealthAndNoCredentialLeak(t *testing.T) {
	srv := fakeO2(t, nil)
	r := rig(t)
	if _, err := r.m.Create(integrations.Input{ID: "good", Type: openobserve.ID, Config: cfg(srv.URL, nil)}, "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.Create(integrations.Input{ID: "bad", Type: openobserve.ID,
		Config: cfg(srv.URL, integrations.Config{"password": "env:PANOPTICON_INT_BAD"})}, "t"); err != nil {
		t.Fatal(err)
	}
	var good, bad integrations.View
	eventually(t, "health", func() bool {
		good, _ = r.m.Get("good")
		bad, _ = r.m.Get("bad")
		return good.Health.LastOKAt.After(time.Time{}) && bad.Health.LastError != ""
	})
	if !strings.Contains(bad.Health.LastError, "refused the login") {
		t.Errorf("last error %q", bad.Health.LastError)
	}
	all, _ := json.Marshal([]any{good, bad})
	for _, s := range []string{o2pass, o2tok, "wrong-" + o2pass, base64.StdEncoding.EncodeToString([]byte(o2user + ":wrong-" + o2pass))} {
		if strings.Contains(string(all), s) || strings.Contains(r.logs.String(), s) {
			t.Errorf("credential %q leaked:\n%s\n%s", s, all, r.logs.String())
		}
	}

	// The instance's own view, and an error from History.
	ty, _ := integrations.Lookup(openobserve.ID)
	env := integrations.Env{ID: "x", HTTP: http.DefaultClient, Log: slog.Default(),
		Secrets: map[string]string{"password": "wrong-" + o2pass}}
	inst, err := ty.New(cfg(srv.URL, nil), env)
	if err != nil {
		t.Fatal(err)
	}
	if h := inst.Health(); h.Connected || h.LastError != "" {
		t.Errorf("fresh health %+v", h)
	}
	err = inst.Run(context.Background(), nil)
	if err == nil || strings.Contains(err.Error(), "wrong-") {
		t.Errorf("run: %v", err)
	}
	if h := inst.Health(); h.Connected || h.LastError == "" || strings.Contains(h.LastError, "wrong-") {
		t.Errorf("failed health %+v", h)
	}
	_, err = inst.(integrations.HistorySource).History(context.Background(), integrations.ItemRef{Node: "host1", Key: "cpu/0"}, t0.Add(-time.Hour), t0)
	if err == nil || strings.Contains(err.Error(), "wrong-") || strings.Contains(err.Error(), o2pass) {
		t.Errorf("history error: %v", err)
	}
	env.Secrets = map[string]string{"password": o2pass}
	inst, _ = ty.New(cfg(srv.URL, nil), env)
	if err := inst.Run(context.Background(), nil); err != nil || !inst.Health().Connected {
		t.Errorf("good run: %v %+v", err, inst.Health())
	}
}

// A server that answers 500 with the Authorization header and the password
// in its body: no text the instance produces holds the credentials.
func TestServerErrorBodyIsRedacted(t *testing.T) {
	basic := base64.StdEncoding.EncodeToString([]byte(o2user + ":" + o2pass))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom auth="+r.Header.Get("Authorization")+" password="+o2pass+" b64="+basic, http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	r := rig(t)
	ctx := context.Background()
	res, err := r.m.Test(ctx, integrations.Input{Type: openobserve.ID, Config: cfg(srv.URL, nil)}, "k")
	if err != nil || res.OK || !strings.Contains(res.Summary, "500") {
		t.Fatalf("test: %+v %v", res, err)
	}
	texts := []string{res.Summary}
	if _, err := r.m.Create(integrations.Input{ID: "echo", Type: openobserve.ID, Config: cfg(srv.URL, nil)}, "t"); err != nil {
		t.Fatal(err)
	}
	var v integrations.View
	eventually(t, "health error", func() bool {
		v, _ = r.m.Get("echo")
		return v.Health.LastError != ""
	})
	texts = append(texts, v.Health.LastError)
	h := history(t, r)
	_, err = h.History(ctx, integrations.ItemRef{Node: "host1", Key: "cpu/0"}, t0.Add(-time.Hour), t0)
	if err == nil {
		t.Fatal("history error expected")
	}
	texts = append(texts, err.Error())
	texts = append(texts, r.logs.String())
	for _, txt := range texts {
		for _, s := range []string{o2pass, basic} {
			if strings.Contains(txt, s) {
				t.Errorf("credential %q in %q", s, txt)
			}
		}
	}
}
