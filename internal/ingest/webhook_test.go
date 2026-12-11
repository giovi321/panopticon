package ingest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

func post(h http.Handler, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/api/ingest", strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestWebhook(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	st := state.New(func() time.Time { return now }, 5*time.Minute)
	h := &Webhook{Tokens: map[string]string{"n8n-token-0123456789": "n8n"}, State: st, Now: func() time.Time { return now }}

	cases := []struct {
		name, token, body string
		code              int
		want              string
	}{
		{"no token", "", `{}`, 401, "bearer"},
		{"wrong token", "nope", `{}`, 401, "bearer"},
		{"not json", "n8n-token-0123456789", `hello`, 400, "JSON"},
		{"missing value", "n8n-token-0123456789", `{"node":"a","key":"b"}`, 400, "entry 0: value is required"},
		{"slash in node", "n8n-token-0123456789", `{"node":"a/b","key":"b","value":1}`, 400, "entry 0: node"},
		{"bad time", "n8n-token-0123456789", `{"node":"a","key":"b","value":1,"at":"yesterday"}`, 400, "RFC 3339"},
		{"future", "n8n-token-0123456789", `{"node":"a","key":"b","value":1,"at":"2026-12-07T11:00:00Z"}`, 400, "future"},
		{"object value", "n8n-token-0123456789", `{"node":"a","key":"b","value":{}}`, 400, "number, a string or a bool"},
		{"empty array", "n8n-token-0123456789", `[]`, 400, "between 1"},
		{"one", "n8n-token-0123456789", `{"node":"egret","key":"openobserve/lag","value":42,"unit":"s","name":"Ingest lag"}`, 202, `"accepted":1`},
		{"many", "n8n-token-0123456789", `[{"node":"egret","key":"wazuh/up","value":true},{"node":"egret","key":"note","value":"all fine","at":"2026-12-07T09:00:00Z"}]`, 202, `"accepted":2`},
	}
	for _, c := range cases {
		w := post(h, c.token, c.body)
		if w.Code != c.code || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s: %d %s, want %d containing %q", c.name, w.Code, w.Body, c.code, c.want)
		}
	}
	got := map[string]state.Item{}
	for _, it := range st.Items("egret") {
		got[it.Key] = it
	}
	if len(got) != 3 {
		t.Fatalf("items %v", got)
	}
	if it := got["openobserve/lag"]; *it.Num != 42 || it.Unit != "s" || it.Name != "Ingest lag" || it.Source != "webhook:n8n" {
		t.Errorf("lag %+v", it)
	}
	if it := got["wazuh/up"]; it.Kind != state.KindBool || *it.Num != 1 {
		t.Errorf("bool %+v", it)
	}
	if it := got["note"]; it.Value != "all fine" || it.Seen.Hour() != 9 {
		t.Errorf("text %+v", it)
	}
	// A rejected batch stores nothing.
	post(h, "n8n-token-0123456789", `[{"node":"x","key":"a","value":1},{"node":"x","key":"b"}]`)
	if n := len(st.Items("x")); n != 0 {
		t.Errorf("half a bad batch stored %d items", n)
	}
}
