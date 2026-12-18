package declarative_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/declarative"
	"github.com/giovi321/panopticon/internal/integrations/inttest"
	_ "github.com/giovi321/panopticon/internal/integrations/push"
)

const (
	plaudFail = `{"source":"plaud-sync","host":"GC01servicesSRVR","status":"failure","mode":"","uploaded":0,"reuploaded":0,"failed":1,"detail":"auth: HTTP 401"}`
	plaudOK   = `{"source":"plaud-sync","host":"GC01servicesSRVR","status":"ok","mode":"","uploaded":3,"reuploaded":0,"failed":0,"detail":"synced"}`
	fakeToken = "fake-hook-token-0001"
)

func plaudNodes() []any {
	return []any{map[string]any{
		"ext": "{{ .host | lower }}", "node_id": "{{ .host | lower }}",
		"items": []any{map[string]any{
			"key":     `{{ .source }}{{ if .mode }}-{{ .mode }}{{ end }}/failing`,
			"name":    `{{ .source }}{{ if .mode }} ({{ .mode }}){{ end }} failing`,
			"value":   "status",
			"map":     map[string]any{"failure": true, "partial": true, "ok": false},
			"message": "{{ .detail }} (new {{ .uploaded }}, failed {{ .failed }})",
		}}}}
}

func newWebhook(t *testing.T, extra integrations.Config) *inttest.Rig {
	t.Helper()
	r := inttest.New(t, map[string]string{"PANOPTICON_INT_PLAUD": fakeToken})
	cfg := integrations.Config{"auth": "header", "auth_header": "X-Auth-Token", "secret": "env:PANOPTICON_INT_PLAUD",
		"mode": "issue", "nodes": plaudNodes()}
	for k, v := range extra {
		if v == nil {
			delete(cfg, k)
			continue
		}
		cfg[k] = v
	}
	if _, err := r.M.Create(integrations.Input{ID: "plaud", Type: declarative.WebhookID, Config: cfg}, "tester"); err != nil {
		t.Fatal(err)
	}
	// Wait for the instance to be set up and running.
	r.Eventually("the webhook instance", func() bool {
		v, err := r.M.Get("plaud")
		return err == nil && v.Health.Status == integrations.StatusOK
	})
	return r
}

func hdr(k, v string) http.Header {
	h := http.Header{}
	h.Set(k, v)
	return h
}

func TestWebhookHeaderAuthAcceptsPlaudPayload(t *testing.T) {
	r := newWebhook(t, nil)
	r.State.EnsureNode("gc01servicessrvr", "host", "manual")
	res, err := r.M.Webhook("plaud", hdr("X-Auth-Token", fakeToken), []byte(plaudFail))
	if err != nil {
		t.Fatal(err)
	}
	if res.Items != 1 || len(res.Unmapped) != 0 {
		t.Fatalf("result %+v", res)
	}
	it, ok := r.Item("gc01servicessrvr", "webhook/plaud-sync/failing")
	if !ok {
		t.Fatalf("no item: %+v", r.State.Items(""))
	}
	if it.Value != "true" || string(it.Attributes) != `{"message":"auth: HTTP 401 (new 0, failed 1)"}` {
		t.Fatalf("item %+v attrs %s", it, it.Attributes)
	}
	rc, err := r.M.Receipts("plaud")
	if err != nil || len(rc) != 1 || !rc[0].Accepted || rc[0].Sender != "webhook" || rc[0].Items != 1 {
		t.Fatalf("receipts %+v err %v", rc, err)
	}
}

func TestWebhookWrongSecretIs401AndReceiptHasNoHeader(t *testing.T) {
	r := newWebhook(t, nil)
	wrong := "wrong-token-value-77"
	_, err := r.M.Webhook("plaud", hdr("X-Auth-Token", wrong), []byte(plaudFail))
	if !errors.Is(err, integrations.ErrUnauthorized) {
		t.Fatalf("err %v", err)
	}
	rc, _ := r.M.Receipts("plaud")
	if len(rc) != 1 || rc[0].Accepted || rc[0].Error != "unauthorized" {
		t.Fatalf("receipts %+v", rc)
	}
	if strings.Contains(rc[0].Preview, wrong) || strings.Contains(rc[0].Error, wrong) {
		t.Fatalf("receipt holds the header: %+v", rc[0])
	}
	if _, ok := r.Item("integration.plaud", "webhook/plaud-sync/failing"); ok {
		t.Fatal("a refused post changed state")
	}
	// No header at all is the same refusal.
	if _, err := r.M.Webhook("plaud", http.Header{}, []byte(plaudFail)); !errors.Is(err, integrations.ErrUnauthorized) {
		t.Fatalf("missing header: %v", err)
	}
}

func sign(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestWebhookBearerAndHMAC(t *testing.T) {
	body := plaudFail
	cases := []struct {
		name  string
		extra integrations.Config
		h     http.Header
		ok    bool
	}{
		{"bearer ok", integrations.Config{"auth": "bearer", "auth_header": nil}, hdr("Authorization", "Bearer "+fakeToken), true},
		{"bearer bad", integrations.Config{"auth": "bearer", "auth_header": nil}, hdr("Authorization", "Bearer nope"), false},
		{"bearer wrong scheme", integrations.Config{"auth": "bearer", "auth_header": nil}, hdr("Authorization", fakeToken), false},
		{"hmac ok", integrations.Config{"auth": "hmac", "auth_header": nil}, hdr("X-Signature", sign(fakeToken, body)), true},
		{"hmac bad", integrations.Config{"auth": "hmac", "auth_header": nil}, hdr("X-Signature", sign("other", body)), false},
		{"hmac other body", integrations.Config{"auth": "hmac", "auth_header": nil}, hdr("X-Signature", sign(fakeToken, "{}")), false},
		{"hmac missing", integrations.Config{"auth": "hmac", "auth_header": nil}, http.Header{}, false},
		{"hmac no prefix", integrations.Config{"auth": "hmac", "auth_header": nil}, hdr("X-Signature", strings.TrimPrefix(sign(fakeToken, body), "sha256=")), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newWebhook(t, c.extra)
			_, err := r.M.Webhook("plaud", c.h, []byte(body))
			if c.ok && err != nil {
				t.Fatalf("err %v", err)
			}
			if !c.ok && !errors.Is(err, integrations.ErrUnauthorized) {
				t.Fatalf("err %v", err)
			}
		})
	}
}

func TestWebhookDisabledIs409(t *testing.T) {
	r := newWebhook(t, nil)
	off := false
	if _, err := r.M.Update("plaud", integrations.Patch{Enabled: &off}, "tester"); err != nil {
		t.Fatal(err)
	}
	_, err := r.M.Webhook("plaud", hdr("X-Auth-Token", fakeToken), []byte(plaudFail))
	if !errors.Is(err, integrations.ErrDisabled) {
		t.Fatalf("err %v", err)
	}
	rc, _ := r.M.Receipts("plaud")
	if len(rc) != 1 || rc[0].Accepted {
		t.Fatalf("receipts %+v", rc)
	}
}

func TestWebhookUnknownInstanceIs404(t *testing.T) {
	r := newWebhook(t, nil)
	if _, err := r.M.Webhook("nosuch", http.Header{}, []byte(`{}`)); !errors.Is(err, integrations.ErrNotFound) {
		t.Fatalf("err %v", err)
	}
}

func TestWebhookOnPushInstanceIsNotWebhook(t *testing.T) {
	r := newWebhook(t, nil)
	if _, err := r.M.Create(integrations.Input{ID: "pusher", Type: "push", Config: integrations.Config{"sender": "nas"}}, "tester"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.M.Webhook("pusher", hdr("X-Auth-Token", fakeToken), []byte(`{}`)); !errors.Is(err, integrations.ErrNotWebhook) {
		t.Fatalf("err %v", err)
	}
}

func TestWebhookNotJSONIs400(t *testing.T) {
	r := newWebhook(t, nil)
	_, err := r.M.Webhook("plaud", hdr("X-Auth-Token", fakeToken), []byte(`not json`))
	if !errors.Is(err, integrations.ErrBadBody) {
		t.Fatalf("err %v", err)
	}
	rc, _ := r.M.Receipts("plaud")
	if len(rc) != 1 || rc[0].Accepted || rc[0].Preview != "not json" {
		t.Fatalf("receipts %+v", rc)
	}
}

func TestWebhookUnmappedStatusKeepsValueAndDegrades(t *testing.T) {
	r := newWebhook(t, nil)
	r.State.EnsureNode("gc01servicessrvr", "host", "manual")
	h := hdr("X-Auth-Token", fakeToken)
	if _, err := r.M.Webhook("plaud", h, []byte(plaudFail)); err != nil {
		t.Fatal(err)
	}
	weird := strings.Replace(plaudFail, `"failure"`, `"weird"`, 1)
	res, err := r.M.Webhook("plaud", h, []byte(weird))
	if err != nil {
		t.Fatal(err)
	}
	if res.Items != 0 || len(res.Unmapped) != 1 || res.Unmapped[0] != "plaud-sync/failing=weird" {
		t.Fatalf("result %+v", res)
	}
	if it, _ := r.Item("gc01servicessrvr", "webhook/plaud-sync/failing"); it.Value != "true" {
		t.Fatalf("the value changed: %+v", it)
	}
	v, _ := r.M.Get("plaud")
	if v.Health.Status != integrations.StatusDegraded || !strings.Contains(v.Health.Detail, "weird") {
		t.Fatalf("health %+v", v.Health)
	}
	// A clean post clears it.
	if _, err := r.M.Webhook("plaud", h, []byte(plaudOK)); err != nil {
		t.Fatal(err)
	}
	v, _ = r.M.Get("plaud")
	if v.Health.Status != integrations.StatusOK {
		t.Fatalf("health after a clean post %+v", v.Health)
	}
}

// An ok post without detail does not render the message and is not a
// problem: it must not show the instance as degraded.
func TestWebhookOkWithoutDetailStaysHealthy(t *testing.T) {
	r := newWebhook(t, nil)
	body := `{"source":"plaud-sync","host":"gc01servicessrvr","status":"ok","mode":"","uploaded":0,"failed":0}`
	res, err := r.M.Webhook("plaud", hdr("X-Auth-Token", fakeToken), []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if res.Items != 1 {
		t.Fatalf("result %+v", res)
	}
	if v, _ := r.M.Get("plaud"); v.Health.Status != integrations.StatusOK {
		t.Fatalf("health %+v", v.Health)
	}
}

func TestWebhookUnboundHostLandsOnInstanceNode(t *testing.T) {
	r := newWebhook(t, nil)
	body := strings.Replace(plaudFail, "GC01servicesSRVR", "newbox", 1)
	if _, err := r.M.Webhook("plaud", hdr("X-Auth-Token", fakeToken), []byte(body)); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Item("integration.plaud", "webhook/plaud-sync/failing"); !ok {
		t.Fatalf("not on the instance node: %+v", r.State.Items(""))
	}
	waiting := false
	for _, o := range r.M.Objects() {
		if o.Ext == "newbox" {
			waiting = true
		}
	}
	if !waiting {
		t.Fatalf("the object does not wait in the inbox: %+v", r.M.Objects())
	}
}

func TestWebhookRenameChangesFallbackNodeName(t *testing.T) {
	r := newWebhook(t, nil)
	body := strings.Replace(plaudFail, "GC01servicesSRVR", "newbox", 1)
	if _, err := r.M.Webhook("plaud", hdr("X-Auth-Token", fakeToken), []byte(body)); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.State.Node("integration.plaud"); n.Name == "" || n.Name == "Integration Plaud sync" {
		t.Fatalf("name before rename %q", n.Name)
	}
	name := "Plaud sync"
	if _, err := r.M.Update("plaud", integrations.Patch{Name: &name}, "tester"); err != nil {
		t.Fatal(err)
	}
	r.Eventually("the instance running again", func() bool {
		v, _ := r.M.Get("plaud")
		return v.Health.Status == integrations.StatusOK
	})
	if _, err := r.M.Webhook("plaud", hdr("X-Auth-Token", fakeToken), []byte(body)); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.State.Node("integration.plaud"); n.Name != "Integration Plaud sync" {
		t.Fatalf("name after rename %q", n.Name)
	}
}

func TestWebhookMissingSecretIsAnError(t *testing.T) {
	r := inttest.New(t, nil)
	cfg := integrations.Config{"auth": "header", "auth_header": "X-Auth-Token", "secret": "env:PANOPTICON_INT_PLAUD", "nodes": plaudNodes()}
	if _, err := r.M.Create(integrations.Input{ID: "plaud", Type: declarative.WebhookID, Config: cfg}, "tester"); err != nil {
		t.Fatal(err)
	}
	v, _ := r.M.Get("plaud")
	if v.Health.Status != integrations.StatusError {
		t.Fatalf("health %+v", v.Health)
	}
	if _, err := r.M.Webhook("plaud", hdr("X-Auth-Token", ""), []byte(plaudFail)); err == nil {
		t.Fatal("a post was accepted without a secret")
	}
}

func TestWebhookValidateNeedsAuthHeader(t *testing.T) {
	r := inttest.New(t, map[string]string{"PANOPTICON_INT_PLAUD": fakeToken})
	base := func() integrations.Config {
		return integrations.Config{"auth": "header", "secret": "env:PANOPTICON_INT_PLAUD", "nodes": plaudNodes()}
	}
	_, err := r.M.Create(integrations.Input{ID: "plaud", Type: declarative.WebhookID, Config: base()}, "tester")
	if !errors.Is(err, integrations.ErrInvalid) || !strings.Contains(err.Error(), "config.auth_header") {
		t.Fatalf("err %v", err)
	}
	// auth_header with another auth is refused.
	cfg := base()
	cfg["auth"], cfg["auth_header"] = "bearer", "X-Auth-Token"
	_, err = r.M.Create(integrations.Input{ID: "plaud", Type: declarative.WebhookID, Config: cfg}, "tester")
	if !errors.Is(err, integrations.ErrInvalid) || !strings.Contains(err.Error(), "config.auth_header") {
		t.Fatalf("err %v", err)
	}
	// issue mode needs a mapping.
	cfg = base()
	cfg["auth_header"] = "X-Auth-Token"
	delete(cfg, "nodes")
	if _, err = r.M.Create(integrations.Input{ID: "plaud", Type: declarative.WebhookID, Config: cfg}, "tester"); !errors.Is(err, integrations.ErrInvalid) {
		t.Fatalf("err %v", err)
	}
}

func TestWebhookReceiptRecordsUnmappedValue(t *testing.T) {
	r := newWebhook(t, nil)
	weird := strings.Replace(plaudFail, `"failure"`, `"weird"`, 1)
	if _, err := r.M.Webhook("plaud", hdr("X-Auth-Token", fakeToken), []byte(weird)); err != nil {
		t.Fatal(err)
	}
	rc, _ := r.M.Receipts("plaud")
	if len(rc) != 1 || !rc[0].Accepted || !strings.Contains(rc[0].Error, "plaud-sync/failing=weird") {
		t.Fatalf("receipts %+v", rc)
	}
	// A clean post leaves no note.
	if _, err := r.M.Webhook("plaud", hdr("X-Auth-Token", fakeToken), []byte(plaudOK)); err != nil {
		t.Fatal(err)
	}
	if rc, _ = r.M.Receipts("plaud"); rc[0].Error != "" {
		t.Fatalf("clean receipt has a note: %+v", rc[0])
	}
}

func TestWebhookErrorsReuseExistingKinds(t *testing.T) {
	if !errors.Is(integrations.ErrDisabled, integrations.ErrConflict) || !errors.Is(integrations.ErrNotWebhook, integrations.ErrInvalid) {
		t.Fatal("ErrDisabled must wrap ErrConflict and ErrNotWebhook must wrap ErrInvalid")
	}
}

// stepUntil advances the fake clock a minute at a time until ok holds: the
// check goroutine may not have reached its wait yet, so a single big step
// could be missed.
func stepUntil(t *testing.T, r *inttest.Rig, what string, ok func() bool) {
	t.Helper()
	for n := 0; n < 40; n++ {
		if ok() {
			return
		}
		r.Clock.WaitForWaiters(1, time.Second)
		r.Clock.Advance(time.Minute)
		time.Sleep(10 * time.Millisecond)
	}
	if !ok() {
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestWebhookStaleAfterRaisesSilent(t *testing.T) {
	r := newWebhook(t, integrations.Config{"stale_after": "10m"})
	r.State.EnsureNode("gc01servicessrvr", "host", "manual")
	h := hdr("X-Auth-Token", fakeToken)
	if _, err := r.M.Webhook("plaud", h, []byte(plaudOK)); err != nil {
		t.Fatal(err)
	}
	if it, ok := r.Item("gc01servicessrvr", "webhook/plaud/silent"); !ok || it.Value != "false" {
		t.Fatalf("after the post: %+v %v", it, ok)
	}
	// Silent for less than stale_after: not flagged.
	stepUntil(t, r, "9 minutes", func() bool { return r.Clock.Now().Sub(inttest.T0) >= 9*time.Minute })
	if it, _ := r.Item("gc01servicessrvr", "webhook/plaud/silent"); it.Value != "false" {
		t.Fatalf("flagged early: %+v", it)
	}
	stepUntil(t, r, "silent true", func() bool {
		it, _ := r.Item("gc01servicessrvr", "webhook/plaud/silent")
		return it.Value == "true"
	})
	if d := r.Clock.Now().Sub(inttest.T0); d < 10*time.Minute || d > 12*time.Minute {
		t.Fatalf("flagged after %v", d)
	}
	if _, err := r.M.Webhook("plaud", h, []byte(plaudOK)); err != nil {
		t.Fatal(err)
	}
	if it, _ := r.Item("gc01servicessrvr", "webhook/plaud/silent"); it.Value != "false" {
		t.Fatalf("after the next post: %+v", it)
	}
}

func TestWebhookStaleAfterFallbackNode(t *testing.T) {
	r := newWebhook(t, integrations.Config{"stale_after": "10m"})
	body := strings.Replace(plaudOK, "GC01servicesSRVR", "newbox", 1)
	if _, err := r.M.Webhook("plaud", hdr("X-Auth-Token", fakeToken), []byte(body)); err != nil {
		t.Fatal(err)
	}
	stepUntil(t, r, "silent true", func() bool {
		it, _ := r.Item("integration.plaud", "webhook/plaud/silent")
		return it.Value == "true"
	})
}

func TestWebhookNoStaleAfterNoSilentItem(t *testing.T) {
	r := newWebhook(t, nil)
	r.State.EnsureNode("gc01servicessrvr", "host", "manual")
	if _, err := r.M.Webhook("plaud", hdr("X-Auth-Token", fakeToken), []byte(plaudOK)); err != nil {
		t.Fatal(err)
	}
	r.Clock.Advance(48 * time.Hour)
	time.Sleep(50 * time.Millisecond)
	for _, n := range []string{"gc01servicessrvr", "integration.plaud"} {
		if _, ok := r.Item(n, "webhook/plaud/silent"); ok {
			t.Fatalf("silent item on %s", n)
		}
	}
}

// A problem that is not an unmapped value is reported as it is.
func TestWebhookHealthOnlyUnmappedSaysNotMapped(t *testing.T) {
	nodes := []any{map[string]any{
		"ext": "{{ .host | lower }}", "node_id": "{{ .host | lower }}",
		"items": []any{map[string]any{"key": "{{ .nosuchfield }}/failing", "value": "status",
			"map": map[string]any{"ok": false}}}}}
	r := newWebhook(t, integrations.Config{"nodes": nodes})
	if _, err := r.M.Webhook("plaud", hdr("X-Auth-Token", fakeToken), []byte(plaudOK)); err != nil {
		t.Fatal(err)
	}
	v, _ := r.M.Get("plaud")
	if v.Health.Status != integrations.StatusDegraded || v.Health.Detail == "" || strings.Contains(v.Health.Detail, "not mapped") {
		t.Fatalf("health %+v", v.Health)
	}
}

// A reload (stop, New on the same state) must not forget when a node last
// posted: a script that never posts again is still flagged.
func TestWebhookStaleAfterSurvivesReload(t *testing.T) {
	r := newWebhook(t, integrations.Config{"stale_after": "10m"})
	r.State.EnsureNode("gc01servicessrvr", "host", "manual")
	if _, err := r.M.Webhook("plaud", hdr("X-Auth-Token", fakeToken), []byte(plaudOK)); err != nil {
		t.Fatal(err)
	}
	name := "Plaud sync"
	if _, err := r.M.Update("plaud", integrations.Patch{Name: &name}, "tester"); err != nil {
		t.Fatal(err)
	}
	r.Eventually("the instance running again", func() bool {
		v, _ := r.M.Get("plaud")
		return v.Health.Status == integrations.StatusOK
	})
	stepUntil(t, r, "silent true after the reload", func() bool {
		it, _ := r.Item("gc01servicessrvr", "webhook/plaud/silent")
		return it.Value == "true"
	})
	if d := r.Clock.Now().Sub(inttest.T0); d < 10*time.Minute || d > 12*time.Minute {
		t.Fatalf("flagged after %v", d)
	}
}

// A later instance of the type has the id in its key prefix already.
func TestWebhookSilentKeyOfSecondInstance(t *testing.T) {
	r := newWebhook(t, nil)
	cfg := integrations.Config{"auth": "header", "auth_header": "X-Auth-Token", "secret": "env:PANOPTICON_INT_PLAUD",
		"nodes": plaudNodes(), "stale_after": "10m"}
	if _, err := r.M.Create(integrations.Input{ID: "second", Type: declarative.WebhookID, Config: cfg}, "tester"); err != nil {
		t.Fatal(err)
	}
	r.Eventually("the second instance", func() bool {
		v, err := r.M.Get("second")
		return err == nil && v.Health.Status == integrations.StatusOK
	})
	if _, err := r.M.Webhook("second", hdr("X-Auth-Token", fakeToken), []byte(plaudOK)); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Item("integration.second", "webhook/second/silent"); !ok {
		t.Fatalf("no webhook/second/silent: %+v", r.State.Items(""))
	}
	if _, ok := r.Item("integration.second", "webhook/second/second/silent"); ok {
		t.Fatal("the id is doubled in the key")
	}
}

// A failing post with a message, then an ok post without detail: the old
// message must not stay on the item.
func TestWebhookOkWithoutDetailClearsOldMessage(t *testing.T) {
	r := newWebhook(t, nil)
	r.State.EnsureNode("gc01servicessrvr", "host", "manual")
	h := hdr("X-Auth-Token", fakeToken)
	if _, err := r.M.Webhook("plaud", h, []byte(plaudFail)); err != nil {
		t.Fatal(err)
	}
	it, _ := r.Item("gc01servicessrvr", "webhook/plaud-sync/failing")
	if !strings.Contains(string(it.Attributes), "auth: HTTP 401") {
		t.Fatalf("no message after the failure: %q", it.Attributes)
	}
	body := `{"source":"plaud-sync","host":"gc01servicessrvr","status":"ok","mode":"","uploaded":0,"failed":0}`
	if _, err := r.M.Webhook("plaud", h, []byte(body)); err != nil {
		t.Fatal(err)
	}
	it, _ = r.Item("gc01servicessrvr", "webhook/plaud-sync/failing")
	if strings.Contains(string(it.Attributes), "401") || strings.Contains(string(it.Attributes), "message\":\"") {
		t.Fatalf("stale message kept: %q", it.Attributes)
	}
}

// The next post clears the "no post for" message of the silent item.
func TestWebhookSilentFalseClearsMessage(t *testing.T) {
	r := newWebhook(t, integrations.Config{"stale_after": "10m"})
	r.State.EnsureNode("gc01servicessrvr", "host", "manual")
	h := hdr("X-Auth-Token", fakeToken)
	if _, err := r.M.Webhook("plaud", h, []byte(plaudOK)); err != nil {
		t.Fatal(err)
	}
	stepUntil(t, r, "silent true", func() bool {
		it, _ := r.Item("gc01servicessrvr", "webhook/plaud/silent")
		return it.Value == "true"
	})
	if it, _ := r.Item("gc01servicessrvr", "webhook/plaud/silent"); !strings.Contains(string(it.Attributes), "no post for") {
		t.Fatalf("no silent message: %q", it.Attributes)
	}
	if _, err := r.M.Webhook("plaud", h, []byte(plaudOK)); err != nil {
		t.Fatal(err)
	}
	it, _ := r.Item("gc01servicessrvr", "webhook/plaud/silent")
	if it.Value != "false" || strings.Contains(string(it.Attributes), "no post for") {
		t.Fatalf("after the next post: %+v attrs %q", it, it.Attributes)
	}
}
