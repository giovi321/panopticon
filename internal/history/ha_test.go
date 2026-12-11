package history

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/giovi321/panopticon/internal/store"
)

const token = "llat-test-token-0123456789abcdef"

// fakeHA is a Home Assistant with the websocket entity registry and the
// history REST endpoint.
type fakeHA struct {
	registry     []map[string]any
	history      [][]map[string]any
	registryHits atomic.Int32
	lastQuery    string
	failHistory  bool
}

func (f *fakeHA) server(t *testing.T) *httptest.Server {
	up := websocket.Upgrader{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/websocket", func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		c.WriteJSON(map[string]any{"type": "auth_required", "ha_version": "2026.12.0"})
		var auth map[string]string
		if c.ReadJSON(&auth) != nil {
			return
		}
		if auth["type"] != "auth" || auth["access_token"] != token {
			c.WriteJSON(map[string]any{"type": "auth_invalid", "message": "Invalid access token " + auth["access_token"]})
			return
		}
		c.WriteJSON(map[string]any{"type": "auth_ok"})
		var cmd map[string]any
		if c.ReadJSON(&cmd) != nil {
			return
		}
		if cmd["type"] != "config/entity_registry/list" {
			c.WriteJSON(map[string]any{"id": cmd["id"], "type": "result", "success": false,
				"error": map[string]string{"code": "unknown_command", "message": "Unknown command."}})
			return
		}
		f.registryHits.Add(1)
		// An event before the result, as a busy instance may send.
		c.WriteJSON(map[string]any{"id": 99, "type": "event"})
		c.WriteJSON(map[string]any{"id": cmd["id"], "type": "result", "success": true, "result": f.registry})
	})
	mux.HandleFunc("/api/history/period/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "401: Unauthorized", http.StatusUnauthorized)
			return
		}
		f.lastQuery = r.URL.Path + "?" + r.URL.RawQuery
		if f.failHistory {
			// A misbehaving proxy that echoes the request header.
			http.Error(w, "upstream error for "+r.Header.Get("Authorization"), http.StatusBadGateway)
			return
		}
		json.NewEncoder(w).Encode(f.history)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func newFake() *fakeHA {
	return &fakeHA{
		registry: []map[string]any{
			{"entity_id": "sensor.orion_filesystem_usage", "unique_id": "server-status-orion-fs_usage-root", "platform": "mqtt"},
			{"entity_id": "sensor.other", "unique_id": "server-status-orion-fs_usage-root", "platform": "template"},
			{"entity_id": "binary_sensor.orion_reboot", "unique_id": "x", "platform": "mqtt"},
		},
		history: [][]map[string]any{{
			{"entity_id": "sensor.orion_filesystem_usage", "state": "88.5", "last_changed": "2026-12-01T10:00:00+00:00"},
			{"state": "unavailable", "last_changed": "2026-12-02T10:00:00.5+00:00"},
			{"state": "91.2", "last_changed": "2026-12-02T11:00:00+00:00"},
		}, {
			{"entity_id": "binary_sensor.orion_reboot", "state": "off", "last_updated": "2026-12-01T10:00:00+00:00"},
			{"state": "on", "last_changed": "2026-12-03T10:00:00+00:00"},
		}},
	}
}

func newClient(t *testing.T, url string, now func() time.Time) *HA {
	t.Helper()
	h, err := NewHA(HAConfig{URL: url, Token: token, Timeout: 2 * time.Second, RegistryRefresh: 10 * time.Minute}, now)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestHAResolvesUniqueIDAndReadsHistory(t *testing.T) {
	fake := newFake()
	srv := fake.server(t)
	clock := t0
	h := newClient(t, srv.URL, func() time.Time { return clock })
	h.Discovered("orion", "fs_usage/root", "server-status-orion-fs_usage-root", "")
	h.Discovered("orion", "reboot_required", "", "binary_sensor.orion_reboot")
	h.Discovered("orion", "uptime", "server-status-orion-uptime", "") // not in the registry

	ents, err := h.Entities(context.Background(), []string{"orion/fs_usage/root", "orion/reboot_required", "orion/uptime", "orion/none"})
	if err != nil {
		t.Fatal(err)
	}
	if ents["orion/fs_usage/root"] != "sensor.orion_filesystem_usage" {
		t.Fatalf("unique_id resolved to %q; only the mqtt platform counts", ents["orion/fs_usage/root"])
	}
	if ents["orion/reboot_required"] != "binary_sensor.orion_reboot" {
		t.Fatalf("default entity id resolved to %q", ents["orion/reboot_required"])
	}
	if _, ok := ents["orion/uptime"]; ok || len(ents) != 2 {
		t.Fatalf("unexpected entities %v", ents)
	}

	// Cached: a second lookup within the refresh time does not ask again,
	// one after it does.
	h.Entities(context.Background(), []string{"orion/fs_usage/root"})
	if n := fake.registryHits.Load(); n != 1 {
		t.Fatalf("registry read %d times, want 1", n)
	}
	clock = clock.Add(11 * time.Minute)
	h.Entities(context.Background(), []string{"orion/fs_usage/root"})
	if n := fake.registryHits.Load(); n != 2 {
		t.Fatalf("registry read %d times after the refresh time, want 2", n)
	}

	from, to := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	hist, err := h.History(context.Background(), []string{"sensor.orion_filesystem_usage", "binary_sensor.orion_reboot"}, from, to)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/api/history/period/2026-12-01T00:00:00Z", "end_time=2026-12-08T00%3A00%3A00Z", "minimal_response", "no_attributes",
		"filter_entity_id=binary_sensor.orion_reboot%2Csensor.orion_filesystem_usage"} {
		if !strings.Contains(fake.lastQuery, want) {
			t.Fatalf("query %q lacks %q", fake.lastQuery, want)
		}
	}
	fs := hist["sensor.orion_filesystem_usage"]
	if len(fs) != 3 || *fs[0].Num != 88.5 || fs[1].Num != nil || *fs[2].Num != 91.2 {
		t.Fatalf("filesystem history %+v", fs)
	}
	if !fs[1].At.Equal(time.Date(2026, 12, 2, 10, 0, 0, 5e8, time.UTC)) {
		t.Fatalf("time parsed as %s", fs[1].At)
	}
	rb := hist["binary_sensor.orion_reboot"]
	if len(rb) != 2 || *rb[0].Num != 0 || *rb[1].Num != 1 {
		t.Fatalf("binary sensor history %+v", rb)
	}
}

func TestHATokenNeverInErrors(t *testing.T) {
	fake := newFake()
	fake.failHistory = true
	srv := fake.server(t)
	h := newClient(t, srv.URL, nil)
	_, err := h.History(context.Background(), []string{"sensor.x"}, t0.Add(-time.Hour), t0)
	if err == nil {
		t.Fatal("want an error from a 502")
	}
	if strings.Contains(err.Error(), token) {
		t.Fatalf("token in error: %v", err)
	}

	// A refused token: the server echoes it back in its message.
	bad, err := NewHA(HAConfig{URL: srv.URL, Token: "wrong-" + token}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = bad.Entities(context.Background(), []string{"a/b"})
	if err == nil || strings.Contains(err.Error(), token) {
		t.Fatalf("refused token: err %v", err)
	}
}

// fakeOwn is the own history for the fetcher tests.
type fakeOwn map[string][]store.HistoryPoint

func (f fakeOwn) History(item string, from, to time.Time) ([]store.HistoryPoint, error) {
	return f[item], nil
}

func refs(ids ...string) []ItemRef {
	out := make([]ItemRef, len(ids))
	for i, id := range ids {
		node, key, _ := strings.Cut(id, "/")
		out[i] = ItemRef{ID: id, Node: node, Key: key}
	}
	return out
}

func TestFetcherFallsBackPerItem(t *testing.T) {
	fake := newFake()
	srv := fake.server(t)
	h := newClient(t, srv.URL, nil)
	h.Discovered("orion", "fs_usage/root", "server-status-orion-fs_usage-root", "")
	own := &Own{R: fakeOwn{"orion/memory_used": {{At: t0.Add(-time.Hour), Num: f(50)}}}, SampleEvery: 5 * time.Minute}
	fe := &Fetcher{Sources: []Source{h, own}}
	items := refs("orion/fs_usage/root", "orion/memory_used", "orion/uptime")
	got, notes := fe.Fetch(context.Background(), items, t0.Add(-7*24*time.Hour), t0, "")
	if len(notes) != 0 {
		t.Fatalf("notes %v", notes)
	}
	if got[0].Source != SourceHA || got[0].Ref != "sensor.orion_filesystem_usage" || got[0].Hold != 0 {
		t.Fatalf("item 0: %+v", got[0])
	}
	if got[1].Source != SourceOwn || got[1].Hold != 5*time.Minute || !strings.Contains(got[1].Note, "Home Assistant has no entity") {
		t.Fatalf("item 1: %+v", got[1])
	}
	if got[2].Source != SourceNone || !strings.Contains(got[2].Note, "own history has nothing") {
		t.Fatalf("item 2: %+v", got[2])
	}

	// Forcing the own history skips Home Assistant.
	got, _ = fe.Fetch(context.Background(), items[:1], t0.Add(-time.Hour), t0, SourceOwn)
	if got[0].Source != SourceNone {
		t.Fatalf("forced own: %+v", got[0])
	}
	// The order decides: own first wins for an item both cover.
	own.R = fakeOwn{"orion/fs_usage/root": {{At: t0.Add(-time.Hour), Num: f(50)}}}
	got, _ = (&Fetcher{Sources: []Source{own, h}}).Fetch(context.Background(), items[:1], t0.Add(-time.Hour), t0, "")
	if got[0].Source != SourceOwn {
		t.Fatalf("own first: %+v", got[0])
	}
}

func TestFetcherUnreachableHAFallsBack(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nothing listens there any more
	h := newClient(t, url, nil)
	h.Discovered("orion", "memory_used", "uid", "")
	own := &Own{R: fakeOwn{"orion/memory_used": {{At: t0.Add(-time.Hour), Num: f(50)}}}, SampleEvery: time.Minute}
	got, notes := (&Fetcher{Sources: []Source{h, own}}).Fetch(context.Background(), refs("orion/memory_used"), t0.Add(-time.Hour), t0, "")
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "Home Assistant could not be read") {
		t.Fatalf("notes %v", notes)
	}
	if strings.Contains(notes[0], token) {
		t.Fatal("token in note")
	}
	if got[0].Source != SourceOwn || len(got[0].Points) != 1 || !strings.Contains(got[0].Note, "could not be read") {
		t.Fatalf("got %+v", got[0])
	}
}
