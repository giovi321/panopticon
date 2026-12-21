package api_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/triage"
)

type failTarget struct{}

func (failTarget) Name() string { return "webhook" }
func (failTarget) Run(context.Context, triage.Request) (triage.Answer, error) {
	return triage.Answer{}, errors.New("connection refused")
}

// selfRig is a rig whose server has the self-metrics hooks set by mut.
func selfRig(t *testing.T, authn *auth.Authenticator, mut func(r *rig, s *api.Server)) *rig {
	t.Helper()
	r := newRig(t, authn)
	s := &api.Server{State: r.st, Version: "sha-test", Now: func() time.Time { return r.now }, Engine: r.eng,
		DeleteNode: r.db.DeleteNode, Auth: authn, Map: r.m}
	mut(r, s)
	r.h = s.Handler()
	return r
}

type healthBody struct {
	Status                     string              `json:"status"`
	IngestAgeSeconds           map[string]*float64 `json:"ingestAgeSeconds"`
	OutboxPending              *int                `json:"outboxPending"`
	OutboxOldestPendingSeconds *float64            `json:"outboxOldestPendingSeconds"`
	LastSnapshotAt             string              `json:"lastSnapshotAt"`
	LastSnapshotError          string              `json:"lastSnapshotError"`
	Triage                     []struct{ Name, State string }
}

func TestHealthSelfMetrics(t *testing.T) {
	var snapErr error
	var snapAt time.Time
	var oldest time.Time
	pending := 0
	r := selfRig(t, nil, func(r *rig, s *api.Server) {
		s.MQTT = func() bool { return true }
		s.Ingest = http.NotFoundHandler()
		s.Backlog = func() (int, time.Time, error) { return pending, oldest, nil }
		s.LastSnapshot = func() (time.Time, error) { return snapAt, snapErr }
	})

	// Nothing reported yet: configured paths are listed as null, no outbox
	// age, no snapshot.
	h := decode[healthBody](t, r.do("GET", "/api/health", ""))
	if h.Status != "ok" || len(h.IngestAgeSeconds) != 2 || h.IngestAgeSeconds["mqtt"] != nil || h.IngestAgeSeconds["webhook"] != nil {
		t.Fatalf("empty health = %+v", h)
	}
	if h.OutboxPending == nil || *h.OutboxPending != 0 || h.OutboxOldestPendingSeconds != nil || h.LastSnapshotAt != "" {
		t.Fatalf("empty health = %+v", h)
	}

	// Values arrive on two paths; time passes on the fake clock.
	r.st.SetAvailability("host1", "server-status", true)
	r.now = r.now.Add(30 * time.Second)
	r.st.Observe(state.Observation{Node: "host1", Key: "k", Source: "webhook:ha", Raw: "1"})
	r.now = r.now.Add(10 * time.Second)
	pending, oldest = 3, r.now.Add(-90*time.Second)
	snapAt = r.now.Add(-time.Hour)
	h = decode[healthBody](t, r.do("GET", "/api/health", ""))
	if a := h.IngestAgeSeconds["mqtt"]; a == nil || *a != 40 {
		t.Errorf("mqtt age = %v, want 40", a)
	}
	if a := h.IngestAgeSeconds["webhook"]; a == nil || *a != 10 {
		t.Errorf("webhook age = %v, want 10", a)
	}
	if strings.Contains(r.do("GET", "/api/health", "").Body.String(), "host1") {
		t.Error("health names a host")
	}
	if h.OutboxPending == nil || *h.OutboxPending != 3 || h.OutboxOldestPendingSeconds == nil || *h.OutboxOldestPendingSeconds != 90 {
		t.Errorf("outbox = %v, %v", h.OutboxPending, h.OutboxOldestPendingSeconds)
	}
	if h.LastSnapshotAt != "2026-12-07T09:00:40Z" || h.LastSnapshotError != "" {
		t.Errorf("snapshot = %q, %q", h.LastSnapshotAt, h.LastSnapshotError)
	}

	// A failed snapshot, a stale ingest and a backlog do not degrade.
	snapErr = errors.New("disk full")
	r.now = r.now.Add(24 * time.Hour)
	w := r.do("GET", "/api/health", "")
	r.want(w, 200)
	h = decode[healthBody](t, w)
	if h.Status != "ok" || h.LastSnapshotError != "disk full" {
		t.Errorf("after failure: %+v", h)
	}
	if a := h.IngestAgeSeconds["mqtt"]; a == nil || *a != 86440 {
		t.Errorf("mqtt age after a day = %v", a)
	}
}

func TestHealthKeepsExistingFieldsWithoutHooks(t *testing.T) {
	r := selfRig(t, nil, func(*rig, *api.Server) {})
	body := r.do("GET", "/api/health", "").Body.String()
	for _, want := range []string{`"status":"ok"`, `"version":"sha-test"`, `"mode":"live"`, `"database":"ok"`, `"mqtt":"off"`, `"lastIngestAgeSeconds":null`, `"ingestAgeSeconds":{}`} {
		if !strings.Contains(body, want) {
			t.Errorf("health lacks %s: %s", want, body)
		}
	}
	for _, not := range []string{"outbox", "lastSnapshot", "triage"} {
		if strings.Contains(body, not) {
			t.Errorf("health has %s without its source: %s", not, body)
		}
	}
}

func TestTriageTargetStateInHealthAndMetrics(t *testing.T) {
	var svc *triage.Service
	r := selfRig(t, nil, func(r *rig, s *api.Server) {
		now := func() time.Time { return r.now }
		svc = &triage.Service{Engine: r.eng, Store: r.db, MinInterval: time.Minute, Now: now,
			Builder: &triage.Builder{Src: triage.Sources{Issues: r.eng, State: r.st, Links: r.m.Links}, MaxBytes: 50000, Now: now}}
		svc.Targets = []triage.TargetSpec{{Target: failTarget{}, Timeout: time.Minute}, {Target: &answerTarget{}, Timeout: time.Minute}}
		s.Triage = svc
	})
	h := decode[healthBody](t, r.do("GET", "/api/health", ""))
	if len(h.Triage) != 2 || h.Triage[0].State != "untested" || h.Triage[1].State != "untested" {
		t.Fatalf("before a run: %+v", h.Triage)
	}
	if _, err := r.db.TriageCursor(); err != nil {
		t.Fatal(err)
	}
	id := r.raise()
	if err := svc.Ask(id, "", "me"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Poll(); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	w := r.do("GET", "/api/health", "")
	r.want(w, 200)
	h = decode[healthBody](t, w)
	if h.Triage[0].Name != "webhook" || h.Triage[0].State != "unavailable" || h.Triage[1].Name != "claudecode" || h.Triage[1].State != "ok" {
		t.Fatalf("after a run: %+v", h.Triage)
	}
	if strings.Contains(w.Body.String(), "connection refused") {
		t.Error("health leaks the target error")
	}
	m := r.do("GET", "/metrics", "").Body.String()
	for _, want := range []string{`panopticon_triage_target_up{target="webhook"} 0`, `panopticon_triage_target_up{target="claudecode"} 1`} {
		if !strings.Contains(m, want) {
			t.Errorf("metrics lack %s:\n%s", want, m)
		}
	}
}

func TestMetricsFormatAndValues(t *testing.T) {
	var snapAt time.Time
	r := selfRig(t, nil, func(r *rig, s *api.Server) {
		s.Version = `v1"x`
		s.MQTT = func() bool { return false }
		s.Ping = func(context.Context) error { return nil }
		s.Backlog = func() (int, time.Time, error) { return 2, r.now.Add(-5 * time.Minute), nil }
		s.LastSnapshot = func() (time.Time, error) { return snapAt, nil }
	})
	r.raise()
	r.st.SetAvailability("host1", "probe", true)
	r.now = r.now.Add(15 * time.Second)
	snapAt = time.Unix(1796637600, 0)

	w := r.do("GET", "/metrics", "")
	r.want(w, 200)
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Errorf("content type %q", ct)
	}
	body := w.Body.String()
	for _, want := range []string{
		"# TYPE panopticon_build_info gauge\n",
		`panopticon_build_info{version="v1\"x"} 1` + "\n",
		"panopticon_database_up 1\n",
		"panopticon_mqtt_connected 0\n",
		`panopticon_ingest_age_seconds{source="probe"} 15` + "\n",
		"panopticon_outbox_pending 2\n",
		"panopticon_outbox_oldest_pending_age_seconds 300\n",
		"panopticon_last_snapshot_timestamp_seconds 1796637600\n",
		"panopticon_open_issues 1\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics lack %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "host1") || strings.Contains(body, "orion") {
		t.Errorf("metrics name a host:\n%s", body)
	}
	for _, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
		if line == "" || strings.HasPrefix(line, "# HELP ") || strings.HasPrefix(line, "# TYPE ") {
			continue
		}
		if f := strings.Fields(line); len(f) != 2 || !strings.HasPrefix(f[0], "panopticon_") {
			t.Errorf("malformed sample %q", line)
		}
	}
}

func TestMetricsGateValues(t *testing.T) {
	var at time.Time
	r := selfRig(t, nil, func(r *rig, s *api.Server) {
		s.GateCounts = func(now time.Time) (channels.GateCounts, error) {
			at = now
			return channels.GateCounts{FailOpen: 3, Gated: 2, HeldOpen: 1}, nil
		}
	})
	body := r.do("GET", "/metrics", "").Body.String()
	for _, want := range []string{
		"# TYPE panopticon_gate_fail_open gauge\n",
		"panopticon_gate_fail_open 3\n",
		"# TYPE panopticon_gate_gated gauge\n",
		"panopticon_gate_gated 2\n",
		"panopticon_gate_held_open 1\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics lack %q:\n%s", want, body)
		}
	}
	if !at.Equal(r.now) {
		t.Errorf("counted at %v, want the server clock %v", at, r.now)
	}
}

func TestMetricsOmitUnknownValues(t *testing.T) {
	r := selfRig(t, nil, func(r *rig, s *api.Server) {
		s.MQTT = func() bool { return true }
		s.LastSnapshot = func() (time.Time, error) { return time.Time{}, nil }
	})
	body := r.do("GET", "/metrics", "").Body.String()
	for _, not := range []string{"last_snapshot", "outbox", "triage", `ingest_age_seconds{`, "gate"} {
		if strings.Contains(body, not) {
			t.Errorf("metrics have %s although unknown:\n%s", not, body)
		}
	}
	if !strings.Contains(body, "panopticon_mqtt_connected 1\n") {
		t.Errorf("metrics lack mqtt:\n%s", body)
	}
}

func TestMetricsSitBehindAuth(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse battery"), bcrypt.MinCost)
	a, err := auth.New(t.Context(), config.Auth{Basic: config.Basic{Users: []config.BasicUser{{Name: "alex", PasswordHash: string(hash)}}}}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	r := selfRig(t, a, func(r *rig, s *api.Server) {
		s.SwitchSender = func(q *http.Request) (string, bool) {
			return "scraper", q.Header.Get("Authorization") == "Bearer good-token"
		}
	})
	get := func(mut func(*http.Request)) int {
		req := httptest.NewRequest("GET", "/metrics", nil)
		mut(req)
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, req)
		return w.Code
	}
	if c := get(func(*http.Request) {}); c != 401 {
		t.Errorf("no credentials: %d", c)
	}
	if c := get(func(q *http.Request) { q.Header.Set("Authorization", "Bearer bad") }); c != 401 {
		t.Errorf("unknown token: %d", c)
	}
	if c := get(func(q *http.Request) { q.Header.Set("Authorization", "Bearer good-token") }); c != 200 {
		t.Errorf("sender token: %d", c)
	}
	if c := get(func(q *http.Request) { q.SetBasicAuth("alex", "correct horse battery") }); c != 200 {
		t.Errorf("basic auth: %d", c)
	}
	if c := get(func(q *http.Request) { q.SetBasicAuth("alex", "wrong") }); c != 401 {
		t.Errorf("wrong password: %d", c)
	}
	// The sender token opens /metrics only, not the rest of the API.
	req := httptest.NewRequest("GET", "/api/rules", nil)
	req.Header.Set("Authorization", "Bearer good-token")
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	if w.Code != 401 {
		t.Errorf("sender token on /api/rules: %d", w.Code)
	}
	// Health stays open.
	if w := r.do("GET", "/api/health", ""); w.Code != 200 {
		t.Errorf("health: %d", w.Code)
	}
}
