package api_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
)

type sink struct {
	sent []channels.Delivery
	err  error
}

func (s *sink) Send(_ context.Context, d channels.Delivery) error {
	if s.err != nil {
		return s.err
	}
	s.sent = append(s.sent, d)
	return nil
}

// withChannels rebuilds the rig's handler with an outbox: a webhook-like
// sink "hook" and a telegram channel that is switched off.
func withChannels(t *testing.T, authn *auth.Authenticator) (*rig, *channels.Outbox, *sink) {
	t.Helper()
	r := newRig(t, nil)
	hook := &sink{}
	tg, err := channels.Build(config.Channel{ID: "telegram", Type: "telegram", Enabled: new(bool), Events: []string{"raised", "worse"},
		Settings: map[string]any{"chat_id": "-100", "token_env": "TG_TOKEN"}, Secrets: map[string]string{"token": "123:secret-token"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	o, err := channels.New(r.db, []channels.Spec{
		{ID: "hook", Type: "webhook", Enabled: true, Events: []string{"all"}, Settings: map[string]any{"url": "https://example/in"}, Channel: hook},
		tg,
	}, "https://panopticon.example", channels.DefaultBackoff(), func() time.Time { return r.now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := &api.Server{State: r.st, Now: func() time.Time { return r.now }, Engine: r.eng, DeleteNode: r.db.DeleteNode, Auth: authn, Map: r.m,
		Outbox: o, Vault: func() string { return "unavailable" }}
	r.h = srv.Handler()
	return r, o, hook
}

func TestChannelsList(t *testing.T) {
	r, _, _ := withChannels(t, nil)
	w := r.do("GET", "/api/channels", "")
	r.want(w, 200)
	if strings.Contains(w.Body.String(), "secret-token") || strings.Contains(w.Body.String(), "TG_TOKEN") {
		t.Fatalf("secret in output: %s", w.Body.String())
	}
	cs := decode[[]channels.Info](t, w)
	if len(cs) != 2 || cs[0].ID != "hook" || !cs[0].Enabled || cs[1].ID != "telegram" || cs[1].Enabled ||
		strings.Join(cs[1].Events, ",") != "raised,worse" || cs[1].Settings["chat_id"] != "-100" {
		t.Fatalf("%+v", cs)
	}
}

func TestChannelTest(t *testing.T) {
	r, _, hook := withChannels(t, nil)
	w := r.do("POST", "/api/channels/hook/test", "")
	r.want(w, 200)
	if len(hook.sent) != 1 || hook.sent[0].Kind != channels.KindTest {
		t.Fatalf("sent %+v", hook.sent)
	}
	r.want(r.do("POST", "/api/channels/nope/test", ""), 404)
	hook.err = errors.New("connection refused")
	w = r.do("POST", "/api/channels/hook/test", "")
	r.want(w, 502)
	if !strings.Contains(w.Body.String(), "connection refused") {
		t.Fatalf("%s", w.Body.String())
	}
}

func TestIssueDeliveries(t *testing.T) {
	r, o, hook := withChannels(t, nil)
	id := r.raise()
	if err := o.Dispatch(); err != nil {
		t.Fatal(err)
	}
	if _, err := o.DeliverDue(context.Background(), "hook"); err != nil {
		t.Fatal(err)
	}
	if len(hook.sent) != 1 {
		t.Fatalf("hook got %d", len(hook.sent))
	}
	w := r.do("GET", "/api/issues/L"+itoa(id)+"/deliveries", "")
	r.want(w, 200)
	ds := decode[[]channels.Record](t, w)
	if len(ds) != 1 || ds[0].Channel != "hook" || ds[0].Kind != "raised" || ds[0].Status != "sent" || len(ds[0].Attempts) != 1 || !ds[0].Attempts[0].OK {
		t.Fatalf("%+v", ds)
	}
	r.want(r.do("GET", "/api/issues/L999/deliveries", ""), 404)
	r.want(r.do("GET", "/api/issues/x/deliveries", ""), 400)
}

func TestRuleRoutesAndTrack(t *testing.T) {
	r, _, _ := withChannels(t, nil)
	body := `{"name":"Disk","selector":{"key":"fs_usage/*"},"raise":"[VALUE] > 90","clear":"[VALUE] < 85"}`
	w := r.do("POST", "/api/rules", body)
	r.want(w, 201)
	rule := decode[engine.Rule](t, w)
	if rule.Track != "lasting" || rule.Routes != nil {
		t.Fatalf("defaults: %+v", rule)
	}
	id := itoa(rule.ID)
	w = r.do("PATCH", "/api/rules/"+id, `{"routes":{"raised":["hook","telegram"],"recovered":["hook"]},"track":"always"}`)
	r.want(w, 200)
	rule = decode[engine.Rule](t, w)
	if rule.Track != "always" || len(rule.Routes["raised"]) != 2 || len(rule.Routes["recovered"]) != 1 {
		t.Fatalf("patched: %+v", rule)
	}
	// A PATCH with routes replaces them.
	w = r.do("PATCH", "/api/rules/"+id, `{"routes":{"worse":["hook"]}}`)
	r.want(w, 200)
	if rule = decode[engine.Rule](t, w); len(rule.Routes) != 1 || rule.Routes["worse"][0] != "hook" {
		t.Fatalf("replace: %+v", rule.Routes)
	}
	// The stored rule reads back the same.
	for _, x := range decode[[]engine.Rule](t, r.do("GET", "/api/rules", "")) {
		if x.ID == rule.ID && (x.Track != "always" || x.Routes["worse"][0] != "hook") {
			t.Fatalf("stored: %+v", x)
		}
	}
	for _, c := range []struct{ body, want string }{
		{`{"routes":{"raised":["pager"]}}`, `no channel \"pager\"`},
		{`{"routes":{"opened":["hook"]}}`, `kind \"opened\"`},
		{`{"track":"sometimes"}`, `track \"sometimes\"`},
	} {
		w := r.do("PATCH", "/api/rules/"+id, c.body)
		if w.Code != 400 || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s: %d %s", c.body, w.Code, w.Body.String())
		}
	}
	w = r.do("POST", "/api/rules", `{"name":"X","selector":{"key":"k"},"raise":"[VALUE] > 1","clear":"[VALUE] < 1","routes":{"raised":["nope"]}}`)
	if w.Code != 400 {
		t.Errorf("create with unknown channel: %d", w.Code)
	}
	// Clients that do not know routes keep working: null clears them.
	w = r.do("PATCH", "/api/rules/"+id, `{"routes":null,"enabled":false}`)
	r.want(w, 200)
	if rule = decode[engine.Rule](t, w); rule.Routes != nil || rule.Enabled {
		t.Fatalf("null routes: %+v", rule)
	}
}

func TestHealthShowsVault(t *testing.T) {
	r, _, _ := withChannels(t, nil)
	w := r.do("GET", "/api/health", "")
	r.want(w, 200) // an unavailable vault does not degrade the health
	if h := decode[map[string]any](t, w); h["vault"] != "unavailable" || h["status"] != "ok" {
		t.Fatalf("%v", h)
	}
	r0 := newRig(t, nil)
	if h := decode[map[string]any](t, r0.do("GET", "/api/health", "")); h["vault"] != nil {
		t.Fatalf("vault shown without a vault channel: %v", h)
	}
}

func TestChannelEndpointsSitBehindAuth(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse battery"), bcrypt.MinCost)
	a, err := auth.New(t.Context(), config.Auth{Basic: config.Basic{Users: []config.BasicUser{{Name: "alex", PasswordHash: string(hash)}}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, _, hook := withChannels(t, a)
	for _, c := range [][2]string{{"GET", "/api/channels"}, {"GET", "/api/channels/events"}, {"POST", "/api/channels/hook/test"}, {"GET", "/api/issues/1/deliveries"}, {"GET", "/api/channels/hook/deliveries"}} {
		if w := r.do(c[0], c[1], ""); w.Code != 401 {
			t.Errorf("%s %s without credentials: %d", c[0], c[1], w.Code)
		}
	}
	if len(hook.sent) != 0 {
		t.Fatal("test message sent without credentials")
	}
}

func TestChannelDeliveries(t *testing.T) {
	r, o, hook := withChannels(t, nil)
	id := r.raise()
	if err := o.Dispatch(); err != nil {
		t.Fatal(err)
	}
	hook.err = errors.New(`Post "https://hooks.example/in?token=abc123": connection refused`)
	if _, err := o.DeliverDue(context.Background(), "hook"); err != nil {
		t.Fatal(err)
	}
	if err := r.db.InsertNotices([]channels.NewNotice{{Channel: "hook", Kind: "digest", Title: "Daily digest", Body: "x", Ref: "digest:1:1"}}, r.now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	w := r.do("GET", "/api/channels/hook/deliveries", "")
	r.want(w, 200)
	if strings.Contains(w.Body.String(), "abc123") {
		t.Fatalf("token in an error: %s", w.Body.String())
	}
	ob := decode[channels.ChannelOutbox](t, w)
	if ob.Channel != "hook" || ob.Counts.Pending != 2 || ob.Counts.Sent != 0 || ob.Counts.Failed != 0 || !ob.OldestPending.Equal(r.now) {
		t.Fatalf("counts: %+v", ob)
	}
	if len(ob.Deliveries) != 2 {
		t.Fatalf("deliveries: %+v", ob.Deliveries)
	}
	n, d := ob.Deliveries[0], ob.Deliveries[1] // newest first
	if n.Source != "notice" || n.Kind != "digest" || n.Title != "Daily digest" || n.IssueID != 0 {
		t.Fatalf("notice: %+v", n)
	}
	if d.Source != "issue" || d.IssueID != id || d.Kind != "raised" || d.Status != "pending" || d.Attempts != 1 ||
		d.LastError != `Post "https://hooks.example/in?token=xxxxx": connection refused` || d.NextAt.IsZero() || d.Title == "" {
		t.Fatalf("delivery: %+v", d)
	}

	// Sent after the retry: the counts move, the time of the next try goes.
	hook.err = nil
	r.now = d.NextAt
	if _, err := o.DeliverDue(context.Background(), "hook"); err != nil {
		t.Fatal(err)
	}
	ob = decode[channels.ChannelOutbox](t, r.do("GET", "/api/channels/hook/deliveries?limit=1", ""))
	if ob.Counts.Sent != 1 || ob.Counts.Pending != 1 || len(ob.Deliveries) != 1 || ob.Deliveries[0].Source != "notice" {
		t.Fatalf("after retry: %+v", ob)
	}
	ob = decode[channels.ChannelOutbox](t, r.do("GET", "/api/channels/hook/deliveries?limit=0", ""))
	if len(ob.Deliveries) != 0 || ob.Counts.Sent != 1 {
		t.Fatalf("limit 0: %+v", ob)
	}

	// The switched-off telegram channel got nothing.
	ob = decode[channels.ChannelOutbox](t, r.do("GET", "/api/channels/telegram/deliveries", ""))
	if ob.Counts != (channels.OutboxCounts{}) || len(ob.Deliveries) != 0 || !ob.OldestPending.IsZero() {
		t.Fatalf("telegram: %+v", ob)
	}

	r.want(r.do("GET", "/api/channels/nope/deliveries", ""), 404)
	for _, q := range []string{"-1", "201", "x"} {
		r.want(r.do("GET", "/api/channels/hook/deliveries?limit="+q, ""), 400)
	}
}

func TestChannelSettingsMasked(t *testing.T) {
	r := newRig(t, nil)
	o, err := channels.New(r.db, []channels.Spec{
		{ID: "hook", Type: "webhook", Enabled: true, Events: []string{"all"}, Channel: &sink{},
			Settings: map[string]any{"url": "https://user:pw123@hooks.example/in?token=abc123&x=1", "api_key": "k-999", "chat_id": "-100", "n": 5}},
		{ID: "hook2", Type: "webhook", Enabled: true, Events: []string{"all"}, Channel: &sink{},
			Settings: map[string]any{"url": "https://tok456@hooks.example/in"}},
	}, "", channels.DefaultBackoff(), func() time.Time { return r.now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.h = (&api.Server{State: r.st, Now: func() time.Time { return r.now }, Engine: r.eng, Outbox: o}).Handler()
	w := r.do("GET", "/api/channels", "")
	r.want(w, 200)
	for _, secret := range []string{"pw123", "abc123", "k-999", "tok456"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("%q in %s", secret, w.Body.String())
		}
	}
	cs := decode[[]channels.Info](t, w)
	if cs[0].Settings["chat_id"] != "-100" || cs[0].Settings["n"] != float64(5) || cs[0].Settings["api_key"] != api.Masked ||
		!strings.HasPrefix(cs[0].Settings["url"].(string), "https://user:xxxxx@hooks.example/in?") {
		t.Fatalf("%+v", cs[0].Settings)
	}
}

func TestDemoChannels(t *testing.T) {
	r := newRig(t, nil)
	r.h = (&api.Server{State: r.st, Now: func() time.Time { return r.now }, Engine: r.eng, Demo: true}).Handler()
	w := r.do("GET", "/api/channels", "")
	r.want(w, 200)
	if strings.Contains(w.Body.String(), "sample-key") {
		t.Fatalf("demo webhook key not masked: %s", w.Body.String())
	}
	cs := decode[[]channels.Info](t, w)
	if len(cs) < 4 {
		t.Fatalf("demo channels: %+v", cs)
	}
	for _, c := range cs {
		w := r.do("GET", "/api/channels/"+c.ID+"/deliveries?limit=5", "")
		r.want(w, 200)
		if ob := decode[channels.ChannelOutbox](t, w); ob.Channel != c.ID || len(ob.Deliveries) > 5 {
			t.Fatalf("%s: %+v", c.ID, ob)
		}
	}
	ob := decode[channels.ChannelOutbox](t, r.do("GET", "/api/channels/hooks/deliveries", ""))
	if ob.Counts.Pending == 0 || ob.Counts.Failed == 0 || ob.OldestPending.IsZero() {
		t.Fatalf("hooks should show a backlog and a failure: %+v", ob.Counts)
	}
	r.want(r.do("POST", "/api/channels/telegram/test", ""), 200)
	r.want(r.do("POST", "/api/channels/hooks/test", ""), 502)
	r.want(r.do("POST", "/api/channels/nope/test", ""), 404)
	r.want(r.do("GET", "/api/channels/nope/deliveries", ""), 404)
	if st := decode[map[string]any](t, r.do("GET", "/api/triage", "")); len(st["targets"].([]any)) == 0 {
		t.Fatalf("demo triage: %v", st)
	}
}

func TestChannelEvents(t *testing.T) {
	r, _, _ := withChannels(t, nil)
	w := r.do("GET", "/api/channels/events", "")
	r.want(w, 200)
	kinds := decode[[]channels.EventKind](t, w)
	if len(kinds) < 10 || kinds[0].Name != "all" || kinds[1].Name != "raised" || kinds[1].Label != "Raised" {
		t.Fatalf("%+v", kinds)
	}
}

func TestChannelsListSource(t *testing.T) {
	r, _, _ := withChannels(t, nil)
	for _, c := range decode[[]channels.Info](t, r.do("GET", "/api/channels", "")) {
		if c.Source != "file" {
			t.Errorf("%s source %q", c.ID, c.Source)
		}
	}
	db, err := channels.New(r.db, []channels.Spec{{ID: "saved", Type: "webhook", Enabled: true, Events: []string{"all"}, Source: "db", Channel: &sink{}}},
		"https://panopticon.example", channels.DefaultBackoff(), func() time.Time { return r.now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cs := db.Channels(); len(cs) != 1 || cs[0].Source != "db" {
		t.Errorf("%+v", cs)
	}
}
