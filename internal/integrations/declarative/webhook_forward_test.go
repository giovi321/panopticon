package declarative_test

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/inttest"
)

type notice struct {
	node     string
	channels []string
	title    string
	body     string
	ref      string
}

type notices struct {
	mu  sync.Mutex
	got []notice
	err error
}

func (n *notices) notify(node string, chans []string, title, body, ref string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.err != nil {
		return n.err
	}
	n.got = append(n.got, notice{node, chans, title, body, ref})
	return nil
}

func (n *notices) list() []notice {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]notice(nil), n.got...)
}

func newForward(t *testing.T, extra integrations.Config) (*inttest.Rig, *notices) {
	t.Helper()
	cfg := integrations.Config{"mode": "forward", "nodes": nil}
	for k, v := range extra {
		cfg[k] = v
	}
	f := newWebhookWith(t, cfg, func(r *inttest.Rig, n *notices) { r.M.SetNotifier(n.notify) })
	return f.rig, f.n
}

type fwdRig struct {
	rig *inttest.Rig
	n   *notices
}

// newWebhookWith is newWebhook with a notifier set before the instance starts.
func newWebhookWith(t *testing.T, extra integrations.Config, set func(*inttest.Rig, *notices)) fwdRig {
	t.Helper()
	r := inttest.New(t, map[string]string{"PANOPTICON_INT_RECORDER": fakeToken})
	n := &notices{}
	set(r, n)
	cfg := integrations.Config{"auth": "header", "auth_header": "X-Auth-Token", "secret": "env:PANOPTICON_INT_RECORDER"}
	for k, v := range extra {
		if v == nil {
			delete(cfg, k)
			continue
		}
		cfg[k] = v
	}
	if _, err := r.M.Create(integrations.Input{ID: "recorder", Name: "Recorder sync", Type: "webhook", Config: cfg}, "tester"); err != nil {
		t.Fatal(err)
	}
	r.Eventually("the webhook instance", func() bool {
		v, err := r.M.Get("recorder")
		return err == nil && v.Health.Status == integrations.StatusOK
	})
	return fwdRig{r, n}
}

func TestForwardModeSendsNoticeNoItem(t *testing.T) {
	r, n := newForward(t, integrations.Config{"forward_channels": []any{"tg", "mq"}})
	res, err := r.M.Webhook("recorder", hdr("X-Auth-Token", fakeToken), []byte(recorderFail))
	if err != nil {
		t.Fatal(err)
	}
	if res.Items != 0 {
		t.Fatalf("result %+v", res)
	}
	got := n.list()
	if len(got) != 1 {
		t.Fatalf("notices %+v", got)
	}
	g := got[0]
	if strings.Join(g.channels, ",") != "tg,mq" || g.title != "Recorder sync" || g.body != "auth: HTTP 401" || g.node != "" {
		t.Fatalf("notice %+v", g)
	}
	rc, _ := r.M.Receipts("recorder")
	if len(rc) != 1 || !rc[0].Accepted || rc[0].Items != 0 {
		t.Fatalf("receipts %+v", rc)
	}
	if want := "recorder:"; !strings.HasPrefix(g.ref, want) {
		t.Fatalf("ref %q", g.ref)
	}
	// The instance's own health item is not a post item.
	for _, it := range r.State.Items("") {
		if strings.HasPrefix(it.Key, "webhook/") {
			t.Fatalf("forward mode wrote an item: %+v", it)
		}
	}
	// A second identical post is a new notice with its own ref.
	if _, err := r.M.Webhook("recorder", hdr("X-Auth-Token", fakeToken), []byte(recorderFail)); err != nil {
		t.Fatal(err)
	}
	got = n.list()
	if len(got) != 2 || got[0].ref == got[1].ref {
		t.Fatalf("refs %+v", got)
	}
}

func TestForwardDefaultTextPicksDetail(t *testing.T) {
	r, n := newForward(t, nil)
	post := func(body string) {
		t.Helper()
		if _, err := r.M.Webhook("recorder", hdr("X-Auth-Token", fakeToken), []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	post(`{"message":"m","text":"t","detail":"d"}`)
	post(`{"detail":"","message":"m","text":"t"}`)
	post(`{"text":"t"}`)
	post(`{"a": 1,  "b": "x"}`)
	long := strings.Repeat("é", 1500)
	post(`{"detail":"` + long + `"}`)
	got := n.list()
	want := []string{"d", "m", "t", `{"a":1,"b":"x"}`, strings.Repeat("é", 1000)}
	if len(got) != len(want) {
		t.Fatalf("notices %+v", got)
	}
	for i, w := range want {
		if got[i].body != w {
			t.Errorf("notice %d: %q, want %q", i, got[i].body, w)
		}
	}
}

func TestForwardTemplateAndNode(t *testing.T) {
	r, n := newForward(t, integrations.Config{
		"forward_text": "{{ .source }} on {{ .host }}: {{ .detail }}",
		"forward_node": "{{ .host }}"})
	if _, err := r.M.Webhook("recorder", hdr("X-Auth-Token", fakeToken), []byte(recorderFail)); err != nil {
		t.Fatal(err)
	}
	got := n.list()
	if len(got) != 1 || got[0].body != "sync-job on App1: auth: HTTP 401" || got[0].node != "app1" {
		t.Fatalf("notices %+v", got)
	}
	// A template the post cannot fill falls back to no node and the default text.
	if _, err := r.M.Webhook("recorder", hdr("X-Auth-Token", fakeToken), []byte(`{"detail":"only"}`)); err != nil {
		t.Fatal(err)
	}
	got = n.list()
	if len(got) != 2 || got[1].body != "only" || got[1].node != "" {
		t.Fatalf("notices %+v", got)
	}
}

func TestForwardHeldIsNotedOnReceipt(t *testing.T) {
	r := newWebhookWith(t, integrations.Config{"mode": "forward", "nodes": nil, "forward_node": "{{ .host }}"},
		func(r *inttest.Rig, n *notices) { n.err = integrations.ErrNoticeHeld; r.M.SetNotifier(n.notify) })
	if _, err := r.rig.M.Webhook("recorder", hdr("X-Auth-Token", fakeToken), []byte(recorderFail)); err != nil {
		t.Fatalf("a held notice is not an error: %v", err)
	}
	rc, _ := r.rig.M.Receipts("recorder")
	if len(rc) != 1 || !rc[0].Accepted || !strings.Contains(rc[0].Error, "held") || !strings.Contains(rc[0].Error, "app1") {
		t.Fatalf("receipts %+v", rc)
	}
}

func TestForwardNotifierErrorFailsThePost(t *testing.T) {
	r := newWebhookWith(t, integrations.Config{"mode": "forward", "nodes": nil, "forward_channels": []any{"nope"}},
		func(r *inttest.Rig, n *notices) {
			n.err = errors.New(`unknown channel "nope"`)
			r.M.SetNotifier(n.notify)
		})
	_, err := r.rig.M.Webhook("recorder", hdr("X-Auth-Token", fakeToken), []byte(recorderFail))
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("err %v", err)
	}
	rc, _ := r.rig.M.Receipts("recorder")
	if len(rc) != 1 || rc[0].Accepted || !strings.Contains(rc[0].Error, "nope") {
		t.Fatalf("receipts %+v", rc)
	}
}

func TestForwardWithoutNotifierFailsThePost(t *testing.T) {
	r := newWebhookWith(t, integrations.Config{"mode": "forward", "nodes": nil}, func(*inttest.Rig, *notices) {})
	if _, err := r.rig.M.Webhook("recorder", hdr("X-Auth-Token", fakeToken), []byte(recorderFail)); err == nil {
		t.Fatal("no notifier, no error")
	}
}

func TestForwardValidation(t *testing.T) {
	r := inttest.New(t, map[string]string{"PANOPTICON_INT_RECORDER": fakeToken})
	base := func() integrations.Config {
		return integrations.Config{"auth": "bearer", "secret": "env:PANOPTICON_INT_RECORDER", "mode": "forward"}
	}
	if _, err := r.M.Create(integrations.Input{ID: "ok", Type: "webhook", Config: base()}, "tester"); err != nil {
		t.Fatalf("forward without nodes: %v", err)
	}
	for name, set := range map[string]map[string]any{
		"bad text template": {"forward_text": "{{ .a "},
		"bad node template": {"forward_node": "{{ end }}"},
		"channels not text": {"forward_channels": []any{1}},
	} {
		cfg := base()
		for k, v := range set {
			cfg[k] = v
		}
		if _, err := r.M.Create(integrations.Input{ID: "bad", Type: "webhook", Config: cfg}, "tester"); !errors.Is(err, integrations.ErrInvalid) {
			t.Errorf("%s: err %v", name, err)
		}
	}
	// In issue mode the forward fields are validated but ignored; nodes stay required.
	cfg := base()
	cfg["mode"] = "issue"
	cfg["forward_text"] = "{{ .detail }}"
	if _, err := r.M.Create(integrations.Input{ID: "iss", Type: "webhook", Config: cfg}, "tester"); !errors.Is(err, integrations.ErrInvalid) {
		t.Errorf("issue mode without nodes: %v", err)
	}
}

func TestForwardChannelsCheckedAtSave(t *testing.T) {
	r := inttest.New(t, map[string]string{"PANOPTICON_INT_RECORDER": fakeToken})
	r.M.SetChannelChecker(func(ids []string) error {
		for _, id := range ids {
			if id == "vault" {
				return errors.New("channel \"vault\" is a vault channel, which cannot take forwarded notices")
			}
			if id != "tg" {
				return errors.New("channel \"" + id + "\" does not exist")
			}
		}
		return nil
	})
	base := func(chans any) integrations.Config {
		c := integrations.Config{"auth": "header", "auth_header": "X-Auth-Token", "secret": "env:PANOPTICON_INT_RECORDER", "mode": "forward"}
		if chans != nil {
			c["forward_channels"] = chans
		}
		return c
	}
	// Empty list and a known id are accepted.
	if _, err := r.M.Create(integrations.Input{ID: "empty", Type: "webhook", Config: base([]any{})}, "tester"); err != nil {
		t.Fatalf("empty list: %v", err)
	}
	if _, err := r.M.Create(integrations.Input{ID: "known", Type: "webhook", Config: base([]any{"tg"})}, "tester"); err != nil {
		t.Fatalf("known id: %v", err)
	}
	// An unknown id is refused at create and at update.
	_, err := r.M.Create(integrations.Input{ID: "bad", Type: "webhook", Config: base([]any{"tg", "nope"})}, "tester")
	if !errors.Is(err, integrations.ErrInvalid) || !strings.Contains(err.Error(), `"nope"`) {
		t.Fatalf("unknown id at create: %v", err)
	}
	_, err = r.M.Update("known", integrations.Patch{Config: base([]any{"nope"})}, "tester")
	if !errors.Is(err, integrations.ErrInvalid) || !strings.Contains(err.Error(), "forward_channels") {
		t.Fatalf("unknown id at update: %v", err)
	}
	// A vault id is refused the way the channel check refuses it.
	_, err = r.M.Create(integrations.Input{ID: "vlt", Type: "webhook", Config: base([]any{"vault"})}, "tester")
	if !errors.Is(err, integrations.ErrInvalid) || !strings.Contains(err.Error(), "vault channel") {
		t.Fatalf("vault id: %v", err)
	}
	// Issue mode ignores forward_channels, so a bad id is accepted.
	iss := base([]any{"nope"})
	iss["mode"] = "issue"
	iss["nodes"] = recorderNodes()
	if _, err := r.M.Create(integrations.Input{ID: "iss", Type: "webhook", Config: iss}, "tester"); err != nil {
		t.Fatalf("issue mode: %v", err)
	}
}
