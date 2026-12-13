package api_test

import (
	"context"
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
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/push"
)

const (
	nasToken   = "nas-reporter-token-0123456789"
	otherToken = "other-sender-token-0123456789"
)

func pushRig(t *testing.T) (*rig, *integrations.Manager) {
	t.Helper()
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse battery"), bcrypt.MinCost)
	a, err := auth.New(t.Context(), config.Auth{Basic: config.Basic{Users: []config.BasicUser{{Name: "alex", PasswordHash: string(hash)}}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := newRig(t, nil)
	now := func() time.Time { return r.now }
	m := integrations.New(integrations.Options{Repo: r.db, State: r.st, Map: r.m, Clock: integrations.NewFakeClock(r.now)})
	ctx, cancel := context.WithCancel(context.Background())
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); m.Wait() })
	if _, err := m.Create(integrations.Input{ID: "nas", Type: push.ID, Config: integrations.Config{"sender": "nas-reporter"}}, "tester"); err != nil {
		t.Fatal(err)
	}
	wh := &ingest.Webhook{Tokens: map[string]string{nasToken: "nas-reporter", otherToken: "other"}, State: r.st, Now: now}
	srv := &api.Server{State: r.st, Now: now, Engine: r.eng, DeleteNode: r.db.DeleteNode, Auth: a, Map: r.m,
		Ingest: wh, SwitchSender: wh.Sender, Integrations: m}
	r.h = srv.Handler()
	return r, m
}

const pushBody = `{"v":1,"complete":false,
 "nodes":[{"ext":"nas","name":"NAS","kind":"device","tags":["storage"],"up":true}],
 "links":[{"from":"nas","to_node":"orion","type":"network_via"}],
 "items":[{"node":"nas","key":"pool/used_pct","value":71.5,"unit":"%"},{"node":"nas","key":"pool/state","value":"ONLINE"},{"node":"ghost","key":"x","value":1}]}`

func (r *rig) pushAs(token, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w
}

func TestPushAuthentication(t *testing.T) {
	r, _ := pushRig(t)
	const path = "/api/integrations/nas/push"
	r.want(r.pushAs("", path, pushBody), http.StatusUnauthorized)
	r.want(r.pushAs("not-a-token-0123456789", path, pushBody), http.StatusUnauthorized)
	// A signed-in person is not a sender.
	req := httptest.NewRequest("POST", path, strings.NewReader(pushBody))
	req.SetBasicAuth("alex", "correct horse battery")
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	r.want(w, http.StatusUnauthorized)
	// A real sender, but not the one the instance names.
	w = r.pushAs(otherToken, path, pushBody)
	r.want(w, http.StatusForbidden)
	// A sender token reaches the push endpoint, not the rest of the API.
	r.want(r.pushAs(nasToken, "/api/integrations/nas/reload", ""), http.StatusUnauthorized)
	req = httptest.NewRequest("GET", "/api/integrations", nil)
	req.Header.Set("Authorization", "Bearer "+nasToken)
	w = httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	r.want(w, http.StatusUnauthorized)
	// An unknown instance.
	r.want(r.pushAs(nasToken, "/api/integrations/nope/push", pushBody), http.StatusNotFound)
	if n, ok := r.st.Node("nas"); ok {
		t.Fatalf("a refused push made a node: %+v", n)
	}
}

func TestPushAppliesAndReportsWhatWaits(t *testing.T) {
	r, m := pushRig(t)
	r.st.EnsureNode("orion", "host", "manual")
	w := r.pushAs(nasToken, "/api/integrations/nas/push", pushBody)
	r.want(w, http.StatusAccepted)
	res := decode[integrations.PushResult](t, w)
	if res.Nodes != 1 || res.Links != 1 || res.Items != 3 || len(res.Waiting) != 1 || res.Waiting[0] != "ghost" {
		t.Fatalf("result %+v", res)
	}
	n, ok := r.st.Node("nas")
	if !ok || n.Kind != "device" || n.Availability != "online" {
		t.Fatalf("node %+v", n)
	}
	found := map[string]string{}
	for _, it := range r.st.Items("nas") {
		found[it.Key] = it.Value
	}
	if found["push/pool/used_pct"] != "71.5" || found["push/pool/state"] != "ONLINE" {
		t.Fatalf("items %+v", found)
	}
	if v, _ := m.Get("nas"); v.Health.Items != 2 || v.Health.Nodes != 1 {
		t.Fatalf("health %+v", v.Health)
	}

	// A complete snapshot: the objects it does not list are gone.
	r.want(r.pushAs(nasToken, "/api/integrations/nas/push",
		`{"v":1,"complete":true,"nodes":[{"ext":"nas2","name":"NAS 2"}]}`), http.StatusAccepted)
	gone := false
	for _, o := range m.Objects() {
		if o.Ext == "nas" && o.State == integrations.BindGone {
			gone = true
		}
	}
	if !gone {
		t.Fatal("nas is not gone after a complete snapshot without it")
	}
	// A snapshot that is not complete leaves others alone.
	r.want(r.pushAs(nasToken, "/api/integrations/nas/push", `{"v":1,"nodes":[{"ext":"nas","name":"NAS"}]}`), http.StatusAccepted)
	for _, o := range m.Objects() {
		if o.Ext == "nas2" && o.State != integrations.BindActive {
			t.Fatalf("nas2 %+v", o.Binding)
		}
	}
}

func TestPushValidation(t *testing.T) {
	r, _ := pushRig(t)
	for name, c := range map[string]struct{ body, want string }{
		"not json":       {`nope`, "not a push payload"},
		"wrong version":  {`{"v":2,"nodes":[{"ext":"a"}]}`, "v must be 1"},
		"empty":          {`{"v":1}`, "nothing to apply"},
		"unknown field":  {`{"v":1,"node":[{"ext":"a"}]}`, "unknown field"},
		"no ext":         {`{"v":1,"nodes":[{"name":"a"}]}`, "nodes[0].ext"},
		"twice":          {`{"v":1,"nodes":[{"ext":"a"},{"ext":"a"}]}`, "appears twice"},
		"bad kind":       {`{"v":1,"nodes":[{"ext":"a","kind":"toaster"}]}`, "nodes[0].kind"},
		"bad node id":    {`{"v":1,"nodes":[{"ext":"a","node_id":"A B"}]}`, "node_id"},
		"link both ends": {`{"v":1,"links":[{"from":"a","to":"b","to_node":"c","type":"runs_on"}]}`, "exactly one"},
		"link type":      {`{"v":1,"links":[{"from":"a","to":"b","type":"knows"}]}`, "links[0].type"},
		"item no value":  {`{"v":1,"items":[{"node":"a","key":"k"}]}`, "value is required"},
		"item bad value": {`{"v":1,"items":[{"node":"a","key":"k","value":{"a":1}}]}`, "number, a string or a bool"},
		"item future":    {`{"v":1,"items":[{"node":"a","key":"k","value":1,"at":"2027-01-01T00:00:00Z"}]}`, "future"},
		"item bad time":  {`{"v":1,"items":[{"node":"a","key":"k","value":1,"at":"yesterday"}]}`, "RFC 3339"},
		"two documents":  {`{"v":1,"nodes":[{"ext":"a"}]} {"v":1}`, "more than one"},
	} {
		w := r.pushAs(nasToken, "/api/integrations/nas/push", c.body)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	if _, ok := r.st.Node("a"); ok {
		t.Fatal("a refused payload made a node")
	}
	big := `{"v":1,"items":[{"node":"a","key":"k","value":"` + strings.Repeat("x", 5<<20) + `"}]}`
	r.want(r.pushAs(nasToken, "/api/integrations/nas/push", big), http.StatusRequestEntityTooLarge)
}

func TestPushToANonPushInstance(t *testing.T) {
	r, m := pushRig(t)
	if _, err := m.Create(integrations.Input{ID: "other", Type: push.ID, Enabled: ptr(false), Config: integrations.Config{"sender": "nas-reporter"}}, "t"); err != nil {
		t.Fatal(err)
	}
	r.want(r.pushAs(nasToken, "/api/integrations/other/push", pushBody), http.StatusConflict)
}

func ptr[T any](v T) *T { return &v }

func TestPushReceipts(t *testing.T) {
	r, _ := pushRig(t)
	const path = "/api/integrations/nas/push"
	r.want(r.pushAs(nasToken, path, pushBody), http.StatusAccepted)
	r.want(r.pushAs(nasToken, path, `{"v":2}`), http.StatusBadRequest)
	r.want(r.pushAs(otherToken, path, pushBody), http.StatusForbidden)

	var getAt func(path, token string) *httptest.ResponseRecorder
	get := func(token string) *httptest.ResponseRecorder { return getAt("/api/integrations/nas/receipts", token) }
	getAt = func(path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		} else {
			req.SetBasicAuth("alex", "correct horse battery")
		}
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, req)
		return w
	}
	// A sender token does not read the inbox.
	r.want(get(nasToken), http.StatusUnauthorized)
	w := get("")
	r.want(w, http.StatusOK)
	list := decode[[]integrations.Receipt](t, w)
	if len(list) != 3 {
		t.Fatalf("%+v", list)
	}
	// Newest first: the refused sender, the refused payload, the accepted one.
	if list[0].Accepted || list[0].Sender != "other" || !strings.Contains(list[0].Error, "token belongs to sender") {
		t.Fatalf("wrong sender %+v", list[0])
	}
	if list[1].Accepted || !strings.Contains(list[1].Error, "v must be 1") || list[1].Preview != `{"v":2}` || list[1].Size != 7 {
		t.Fatalf("invalid payload %+v", list[1])
	}
	ok := list[2]
	if !ok.Accepted || ok.Error != "" || ok.Nodes != 1 || ok.Links != 1 || ok.Items != 3 || ok.WaitingN != 1 ||
		len(ok.Waiting) != 1 || ok.Waiting[0] != "ghost" || ok.Size != len(pushBody) || ok.Sender != "nas-reporter" || !ok.At.Equal(r.now) {
		t.Fatalf("accepted %+v", ok)
	}
	if strings.Contains(w.Body.String(), nasToken) || strings.Contains(w.Body.String(), otherToken) {
		t.Fatal("a token is in the receipts")
	}
	r.want(getAt("/api/integrations/nope/receipts", ""), http.StatusNotFound)
}
