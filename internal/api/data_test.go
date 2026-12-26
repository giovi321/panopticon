package api_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/storage"
	"github.com/giovi321/panopticon/internal/store"
)

type dataRig struct {
	t      *testing.T
	db     *store.Store
	keeper *storage.Keeper
	h      http.Handler
	now    time.Time
	dir    string
}

func newDataRig(t *testing.T, yaml string) *dataRig {
	t.Helper()
	r := &dataRig{t: t, now: time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)}
	getenv := func(string) string { return "" }
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("auth: {mode: none}\n"+yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	file, _, err := config.LoadWithSources(p, getenv)
	if err != nil {
		t.Fatal(err)
	}
	r.dir = t.TempDir()
	r.db, err = store.Open(filepath.Join(r.dir, "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.db.Close() })
	sealer, _ := sealing.FromEnv(getenv)
	eff, err := settings.Resolve(file, getenv, nil, settings.StoreOpener(sealer, r.db))
	if err != nil {
		t.Fatal(err)
	}
	live := settings.NewLive(&eff)
	r.keeper, err = storage.New(r.db, storage.Options{Dir: filepath.Join(r.dir, "snaps"), Keep: *eff.Config.Storage.Snapshot.Keep,
		At: "03:30", ResolvedDays: *eff.Config.Storage.Retention.ResolvedDays,
		Clock: storage.Clock{Now: func() time.Time { return r.now }, After: time.After}, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	r.keeper.SetPolicy(func() map[string]time.Duration { return storage.PolicyFrom(live.Get().Config) })
	r.db.SetSnapshotInfo(r.keeper.SnapshotInfo)
	srv := &api.Server{State: state.New(func() time.Time { return r.now }, 5*time.Minute), Now: func() time.Time { return r.now },
		Config: live, ConfigStore: r.db, Data: r.db, Housekeeping: r.keeper}
	inner := srv.Handler()
	r.h = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		inner.ServeHTTP(w, req.WithContext(auth.WithUser(req.Context(), &auth.User{Name: "alex", Method: "basic"})))
	})
	return r
}

func (r *dataRig) do(method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader("")))
	return w
}

func (r *dataRig) oldNotices(n int, at time.Time) {
	r.t.Helper()
	for i := 0; i < n; i++ {
		if err := r.db.InsertNotices([]channels.NewNotice{{Channel: "c", Kind: "k", Title: "t", Body: "b", Ref: at.Format(time.RFC3339) + string(rune('a'+i))}}, at); err != nil {
			r.t.Fatal(err)
		}
	}
	ns, _ := r.db.Notices()
	for _, x := range ns {
		if err := r.db.RecordNoticeAttempt(x.ID, at, "", channels.StatusSent, at); err != nil {
			r.t.Fatal(err)
		}
	}
}

type storeRow struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	Rows         int64  `json:"rows"`
	Bytes        int64  `json:"bytes"`
	RetentionKey string `json:"retentionKey"`
	Retention    *struct {
		Value  any    `json:"value"`
		Source string `json:"source"`
	} `json:"retention"`
	LastRun    string `json:"lastRun"`
	LastResult string `json:"lastResult"`
}

func TestDataStoresListed(t *testing.T) {
	r := newDataRig(t, "storage: {retention: {notices_days: 30}}\n")
	r.oldNotices(3, r.now.Add(-2*24*time.Hour))
	w := r.do("GET", "/api/data/stores")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var rows []storeRow
	if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	var ids []string
	by := map[string]storeRow{}
	for _, x := range rows {
		ids = append(ids, x.ID)
		by[x.ID] = x
	}
	want := "issues,history,notices,mcp_audit,spend,settings_audit,auth_events,sessions,smart,gate,check_results,check_history,telegram_actions,snapshots"
	if strings.Join(ids, ",") != want {
		t.Fatalf("stores %v, want %s", ids, want)
	}
	n := by["notices"]
	if n.Rows != 3 || n.Bytes <= 0 || n.Retention == nil || n.Retention.Source != "default" || n.Retention.Value != float64(30) {
		t.Errorf("notices %+v %+v", n, n.Retention)
	}
	if s := by["spend"]; s.Retention == nil || s.Retention.Source != "default" || s.Retention.Value != float64(0) {
		t.Errorf("spend retention %+v", s.Retention)
	}
	if is := by["issues"]; is.Retention == nil || is.Retention.Value != float64(400) {
		t.Errorf("issues retention %+v", is.Retention)
	}
	if h := by["history"]; h.Retention == nil || h.Retention.Value != "168h0m0s" {
		t.Errorf("history retention %+v", h.Retention)
	}
	if by["snapshots"].RetentionKey != "storage.snapshot.keep" {
		t.Errorf("snapshots %+v", by["snapshots"])
	}
}

func TestApplyRetentionRoute(t *testing.T) {
	r := newDataRig(t, "storage: {retention: {notices_days: 30}}\n")
	r.oldNotices(5, r.now.Add(-40*24*time.Hour))
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(old)
	w := r.do("POST", "/api/data/stores/notices/apply-retention")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var got struct{ Deleted int64 }
	json.Unmarshal(w.Body.Bytes(), &got)
	if got.Deleted != 5 {
		t.Errorf("deleted %d, body %s", got.Deleted, w.Body)
	}
	if !strings.Contains(logs.String(), "alex") || !strings.Contains(logs.String(), "notices") {
		t.Errorf("no log line with the actor: %q", logs.String())
	}
	var rows []storeRow
	json.Unmarshal(r.do("GET", "/api/data/stores").Body.Bytes(), &rows)
	for _, x := range rows {
		if x.ID == "notices" && (x.LastRun == "" || x.LastResult != "deleted 5") {
			t.Errorf("last run %+v", x)
		}
	}
}

func TestApplyRetentionKeepsWithDefault(t *testing.T) {
	r := newDataRig(t, "")
	r.oldNotices(5, r.now.Add(-4000*24*time.Hour))
	w := r.do("POST", "/api/data/stores/notices/apply-retention")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"deleted":0`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if ns, _ := r.db.Notices(); len(ns) != 5 {
		t.Errorf("%d notices left", len(ns))
	}
}

func TestApplyRetentionUnknownStore(t *testing.T) {
	r := newDataRig(t, "")
	if w := r.do("POST", "/api/data/stores/nope/apply-retention"); w.Code != 404 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestCompactRoute(t *testing.T) {
	r := newDataRig(t, "")
	r.oldNotices(300, r.now.Add(-4000*24*time.Hour))
	r.db.SetFreeDisk(func(string) (uint64, error) { return 1, nil })
	w := r.do("POST", "/api/data/compact")
	if w.Code != 409 || !strings.Contains(w.Body.String(), "free disk space") {
		t.Fatalf("low disk: %d %s", w.Code, w.Body)
	}
	r.db.SetFreeDisk(func(string) (uint64, error) { return 1 << 40, nil })
	w = r.do("POST", "/api/data/compact")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var res struct{ Before, After int64 }
	json.Unmarshal(w.Body.Bytes(), &res)
	if res.Before <= 0 || res.After <= 0 {
		t.Errorf("%s", w.Body)
	}
	r.db.SetFreeDisk(func(string) (uint64, error) { return 0, errors.New("no probe") })
	if w := r.do("POST", "/api/data/compact"); w.Code != 409 {
		t.Errorf("unknown free space: %d %s", w.Code, w.Body)
	}
}

func TestSnapshotRoute(t *testing.T) {
	r := newDataRig(t, "")
	w := r.do("POST", "/api/data/snapshot")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "panopticon-2026-12-12.db") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(r.dir, "snaps", "panopticon-2026-12-12.db")); err != nil {
		t.Error(err)
	}
	var rows []storeRow
	json.Unmarshal(r.do("GET", "/api/data/stores").Body.Bytes(), &rows)
	for _, x := range rows {
		if x.ID == "snapshots" && (x.Rows != 1 || x.Bytes <= 0) {
			t.Errorf("snapshots row %+v", x)
		}
	}
	off := newDataRig(t, "storage: {snapshot: {keep: 0}}\n")
	if w := off.do("POST", "/api/data/snapshot"); w.Code != 409 {
		t.Errorf("snapshots off: %d %s", w.Code, w.Body)
	}
}

func TestDataRoutesOffWithoutStore(t *testing.T) {
	srv := &api.Server{State: state.New(time.Now, time.Minute), Now: time.Now}
	for _, c := range [][2]string{{"GET", "/api/data/stores"}, {"POST", "/api/data/compact"}, {"POST", "/api/data/snapshot"}, {"POST", "/api/data/stores/notices/apply-retention"}} {
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, httptest.NewRequest(c[0], c[1], nil))
		if w.Code != 503 {
			t.Errorf("%v: %d", c, w.Code)
		}
	}
}
