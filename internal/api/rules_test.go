package api_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
)

// overrideRig is a signed-in rig with a disk rule over fs_usage/* and two
// items on orion.
func overrideRig(t *testing.T) (*rig, engine.Rule) {
	t.Helper()
	hash, _ := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	a, err := auth.New(t.Context(), config.Auth{Basic: config.Basic{Users: []config.BasicUser{{Name: "alex", PasswordHash: string(hash)}}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := newRig(t, a)
	r.st.SetNodeInfo("orion", "orion", "", "t")
	r.st.EnsureNode("orion", "host", "t")
	for _, k := range []string{"fs_usage/root", "fs_usage/boot"} {
		r.st.SetItemMeta("orion", k, "t", state.Meta{Name: k, Unit: "%", Kind: state.KindNumber})
	}
	w := r.signed("POST", "/api/rules", `{"name":"Disks","selector":{"node":"*","key":"fs_usage/*"},"raise":"[VALUE] > 90","raiseFor":"5m","clear":"[VALUE] < 80","clearFor":"5m","severity":"warning"}`)
	r.want(w, 201)
	return r, decode[engine.Rule](t, w)
}

func (r *rig) signed(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("alex:pw")))
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	return w
}

func TestPutOverride(t *testing.T) {
	r, rule := overrideRig(t)
	w := r.signed("PUT", "/api/rules/"+itoa(rule.ID)+"/overrides/orion", `{"raise":"[VALUE] > 95"}`)
	r.want(w, 200)
	got := decode[engine.Rule](t, w)
	if len(got.Overrides) != 1 {
		t.Fatalf("overrides = %+v", got.Overrides)
	}
	o := got.Overrides[0]
	if o.Node != "orion" || o.Raise != "[VALUE] > 95" || o.SetBy != "alex" || o.Source != "web" || !o.Selected {
		t.Fatalf("override = %+v", o)
	}
}

func TestPutOverrideRefused(t *testing.T) {
	r, rule := overrideRig(t)
	p := "/api/rules/" + itoa(rule.ID) + "/overrides/orion"
	for _, c := range []struct{ body, msg string }{
		{`{}`, "an override sets at least one limit or duration"},
		{`{"raise":"[VALUE] > 90","clear":"[VALUE] < 95"}`, ""},
		{`{"color":1}`, "unknown field"},
	} {
		w := r.signed("PUT", p, c.body)
		if w.Code != 400 || !strings.Contains(w.Body.String(), c.msg) {
			t.Errorf("%s: %d %s", c.body, w.Code, w.Body.String())
		}
	}
	r.want(r.signed("PUT", "/api/rules/9999/overrides/orion", `{"raise":"[VALUE] > 95"}`), 404)
	if w := r.do("PUT", p, `{"raise":"[VALUE] > 95"}`); w.Code != 401 {
		t.Errorf("without credentials: %d", w.Code)
	}
}

func TestDeleteOverride(t *testing.T) {
	r, rule := overrideRig(t)
	p := "/api/rules/" + itoa(rule.ID) + "/overrides/orion"
	r.want(r.signed("PUT", p, `{"raise":"[VALUE] > 95"}`), 200)
	r.want(r.signed("PUT", p, `{"key":"fs_usage/root","raise":"[VALUE] > 97"}`), 200)
	// The keyed one goes alone.
	w := r.signed("DELETE", p+"?key=fs_usage/root", "")
	r.want(w, 200)
	got := decode[engine.Rule](t, w)
	if len(got.Overrides) != 1 || got.Overrides[0].Key != "" {
		t.Fatalf("after keyed delete: %+v", got.Overrides)
	}
	r.want(r.signed("DELETE", p+"?key=fs_usage/root", ""), 404)
	w = r.signed("DELETE", p, "")
	r.want(w, 200)
	if got := decode[engine.Rule](t, w); len(got.Overrides) != 0 {
		t.Fatalf("after delete: %+v", got.Overrides)
	}
	r.want(r.signed("DELETE", p, ""), 404)
}

func TestCheckRoute(t *testing.T) {
	r, rule := overrideRig(t)
	p := "/api/rules/" + itoa(rule.ID) + "/check"
	w := r.signed("POST", p, `{"override":{"node":"orion","raise":"[VALUE] > 95"}}`)
	r.want(w, 200)
	var got struct {
		Items   []map[string]any `json:"items"`
		Matched int              `json:"matched"`
		Summary string           `json:"summary"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 2 || got.Matched != 1 || got.Summary != "No other issue opens or closes" {
		t.Errorf("check = %+v", got)
	}
	for _, it := range got.Items {
		if it["verdict"] != "no_value" || it["own"] != true {
			t.Errorf("item = %v", it)
		}
	}
	r.want(r.signed("POST", "/api/rules/9999/check", `{}`), 404)
	r.want(r.signed("POST", p, `{"rule":{"raise":"nonsense"}}`), 400)
	r.want(r.signed("POST", p, `{"override":{"node":"heron9","raise":"[VALUE] > 95"}}`), 400)
	r.want(r.signed("POST", p, `{"color":1}`), 400)
	if w := r.do("POST", p, `{}`); w.Code != 401 {
		t.Errorf("without credentials: %d", w.Code)
	}
}

func TestGetRuleByID(t *testing.T) {
	r, rule := overrideRig(t)
	w := r.signed("GET", "/api/rules/"+itoa(rule.ID), "")
	r.want(w, 200)
	got := decode[engine.Rule](t, w)
	if got.ID != rule.ID || got.Name != "Disks" {
		t.Fatalf("rule = %+v", got)
	}
	r.want(r.signed("GET", "/api/rules/9999", ""), 404)
	r.want(r.signed("GET", "/api/rules/abc", ""), 400)
}

func TestGetNodeDetail(t *testing.T) {
	r, _ := overrideRig(t)
	w := r.signed("GET", "/api/nodes/orion", "")
	r.want(w, 200)
	got := decode[struct {
		Node  state.Node       `json:"node"`
		State string           `json:"state"`
		Items []map[string]any `json:"items"`
	}](t, w)
	if got.Node.ID != "orion" || got.State == "" || len(got.Items) != 0 && got.Items[0]["node"] != "orion" {
		t.Fatalf("node view = %+v", got)
	}
	r.want(r.signed("GET", "/api/nodes/nosuch", ""), 404)
}

func TestPatchRuleGateOverAPI(t *testing.T) {
	r, rule := overrideRig(t)
	if rule.Gate != engine.GateAI {
		t.Fatalf("new rule gate %q, want ai", rule.Gate)
	}
	r.want(r.signed("PATCH", "/api/rules/"+itoa(rule.ID), `{"gate":"always"}`), 200)
	w := r.signed("GET", "/api/rules/"+itoa(rule.ID), "")
	r.want(w, 200)
	if got := decode[engine.Rule](t, w); got.Gate != engine.GateAlways {
		t.Errorf("gate %q after PATCH", got.Gate)
	}
	w = r.signed("PATCH", "/api/rules/"+itoa(rule.ID), `{"gate":"sometimes"}`)
	r.want(w, 400)
	if !strings.Contains(w.Body.String(), "gate: ai, always or never") {
		t.Errorf("body %s", w.Body.String())
	}
}
