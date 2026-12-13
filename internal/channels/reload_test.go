package channels_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/state"
)

// pubStub is the MQTT connection a channel set shares.
type pubStub struct{ published atomic.Int32 }

func (p *pubStub) Publish(topic string, payload []byte, retain bool) error {
	p.published.Add(1)
	return nil
}
func (p *pubStub) Connected() bool { return true }

// specsOf builds the channels of a config the way the binary does; a channel
// that cannot be built fails the test.
func specsOf(t *testing.T, pub channels.Publisher) func(cfg config.Config) []channels.Spec {
	return func(cfg config.Config) []channels.Spec {
		var out []channels.Spec
		for _, c := range cfg.Channels {
			s, err := channels.Build(c, channels.Fixed(pub), nil)
			if err != nil {
				t.Errorf("channel %s cannot be built: %v", c.ID, err)
				continue
			}
			out = append(out, s)
		}
		return out
	}
}

func startSettings(t *testing.T, yaml string, env map[string]string) settings.Effective {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("auth: {mode: none}\n"+yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	f, src, err := config.LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	e, err := settings.Resolve(f, src, func(k string) string { return env[k] }, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestChannelFromDBDelivers(t *testing.T) {
	var hits atomic.Int32
	var gotPath atomic.Value
	tgStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		gotPath.Store(r.URL.Path)
		hits.Add(1)
		w.Write([]byte(`{"ok":true}`))
	}))
	defer tgStub.Close()

	r := newRig(t)
	pub := &pubStub{}
	eff := startSettings(t, "channels:\n  - {id: mq, type: mqtt}\n", map[string]string{"PANOPTICON_INT_TG": "123:abc"})
	build := specsOf(t, pub)
	o, err := channels.New(r.db, build(eff.Config), "https://panopticon.example", channels.DefaultBackoff(), r.clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	live := settings.NewLive(&eff)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	channels.Follow(ctx, live.Subscribe("channels"), o, func() ([]channels.Spec, []string) {
		cfg := live.Get().Config
		return build(cfg), cfg.Maintenance.PagingChannels
	}, slog.Default())

	if o.Known("tg2") {
		t.Fatal("tg2 is known before it is saved")
	}
	// Add a telegram channel through the config API, as the page does.
	getenv := func(k string) string { return map[string]string{"PANOPTICON_INT_TG": "123:abc"}[k] }
	srv := &api.Server{State: state.New(r.clock, time.Hour), Now: r.clock, Config: live, ConfigStore: r.db, Getenv: getenv,
		Sealer: func() (*sealing.Sealer, error) { return sealing.FromEnv(getenv) }}
	h := srv.Handler()
	row := `{"id":"tg2","type":"telegram","settings":{"chat_id":"42","token_env":"env:PANOPTICON_INT_TG","api_url":` + jsonString(tgStub.URL) + `}}`
	req := httptest.NewRequest("PUT", "/api/config/channels", strings.NewReader(`{"rows":[`+row+`]}`))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(auth.WithUser(req.Context(), &auth.User{Name: "sam", Method: "basic"}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("PUT = %d %s", w.Code, w.Body)
	}
	if rows, _ := r.db.ListRows("channels"); len(rows) != 1 || rows[0].ID != "tg2" {
		t.Fatalf("saved rows = %+v", rows)
	}
	waitFor(t, "the dispatcher to know tg2", func() bool { return o.Known("tg2") })

	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	r.feed("a", "disk", "95")
	step(t, o, "tg2", "mq")
	if hits.Load() != 1 {
		t.Fatalf("telegram requests = %d, want 1", hits.Load())
	}
	if p, _ := gotPath.Load().(string); p != "/bot123:abc/sendMessage" {
		t.Errorf("path = %q", p)
	}
	if pub.published.Load() == 0 {
		t.Error("the file channel, kept across the reload, did not publish")
	}
}

func jsonString(s string) string { b, _ := json.Marshal(s); return string(b) }

func TestReloadKeepsOutboxAndConnection(t *testing.T) {
	r := newRig(t)
	pub := &pubStub{}
	eff := startSettings(t, "channels:\n  - {id: mq, type: mqtt}\n", nil)
	build := specsOf(t, pub)
	o, err := channels.New(r.db, build(eff.Config), "https://panopticon.example", channels.DefaultBackoff(), r.clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	r.feed("a", "disk", "95")
	if err := o.Dispatch(); err != nil {
		t.Fatal(err)
	}
	// One delivery waits in the outbox for mq. Reload with the same channel
	// and a new one: the waiting delivery is still sent, once, and the
	// publisher object is the one the specs hold.
	specs := append(build(eff.Config), channels.Spec{ID: "extra", Type: "fake", Enabled: true, Events: []string{"all"}, Channel: &fake{}})
	if err := o.Reload(specs, nil); err != nil {
		t.Fatal(err)
	}
	if !o.Known("extra") || !o.Known("mq") {
		t.Fatal("channels after the reload are not known")
	}
	if n, err := o.DeliverDue(context.Background(), "mq"); err != nil || n != 1 {
		t.Fatalf("waiting delivery: sent %d, err %v", n, err)
	}
	// One delivery is two publishes (the issue state and the event).
	if pub.published.Load() != 2 {
		t.Errorf("publishes = %d, want 2 (no duplicate, no loss)", pub.published.Load())
	}
	// A channel taken out is no longer known; a bad set changes nothing.
	if err := o.Reload([]channels.Spec{{ID: "x", Type: "fake", Channel: &fake{}}, {ID: "x", Type: "fake", Channel: &fake{}}}, nil); err == nil {
		t.Error("duplicate ids accepted")
	}
	if !o.Known("mq") {
		t.Error("a failed reload changed the channels")
	}
	if err := o.Reload(specs[:1], []string{"nosuch"}); err == nil || !o.Known("extra") {
		t.Errorf("a bad paging list: %v, extra known %v", err, o.Known("extra"))
	}
	if err := o.Reload(specs[:1], nil); err != nil || o.Known("extra") {
		t.Errorf("removal: %v, extra known %v", err, o.Known("extra"))
	}
}

func TestRunFollowsReload(t *testing.T) {
	r := newRig(t)
	a, b := &fake{}, &fake{}
	o := r.outbox(spec("a", a, true, "all"))
	r.rule("disk", engine.SevWarning, engine.TrackNever, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changed, _ := r.eng.Subscribe()
	done := make(chan struct{})
	go func() { o.Run(ctx, changed); close(done) }()

	if err := o.Reload([]channels.Spec{spec("a", a, true, "all"), spec("b", b, true, "all")}, nil); err != nil {
		t.Fatal(err)
	}
	r.feed("n", "disk", "95")
	waitFor(t, "both channels to receive the raise", func() bool { return a.kinds() != "" && b.kinds() != "" })
	// Disabling a channel stops its worker; the other keeps delivering.
	if err := o.Reload([]channels.Spec{spec("a", a, false, "all"), spec("b", b, true, "all")}, nil); err != nil {
		t.Fatal(err)
	}
	r.feed("n", "disk", "50")
	waitFor(t, "b to receive the recovery", func() bool { return b.kinds() == "raised,recovered" })
	time.Sleep(100 * time.Millisecond)
	if a.kinds() != "raised" {
		t.Errorf("a got %s after it was disabled", a.kinds())
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
}
