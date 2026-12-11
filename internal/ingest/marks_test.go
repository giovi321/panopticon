package ingest

import (
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

func TestWebhookMarks(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	st := state.New(func() time.Time { return now }, 5*time.Minute)
	tok := "n8n-token-0123456789"
	h := &Webhook{Tokens: map[string]string{tok: "n8n"}, State: st, Now: func() time.Time { return now }}

	bad := map[string]string{
		`{"node":"a","key":"b","value":1,"kind":"other"}`:                        "only",
		`{"node":"a","key":"b","value":1,"status":503}`:                          "status needs kind",
		`{"node":"a","key":"b","value":1,"nodes":["x y"]}`:                       "nodes",
		`{"node":"a","key":"b","value":1,"kind":"delivery_failure","status":-1}`: "HTTP status",
	}
	for body, want := range bad {
		if w := post(h, tok, body); w.Code != 400 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	item := func(key string) state.Item {
		for _, it := range st.Items("orion") {
			if it.Key == key {
				return it
			}
		}
		t.Fatalf("no item %s", key)
		return state.Item{}
	}
	for _, c := range []struct {
		body, key, class string
	}{
		{`{"node":"orion","key":"deliver/a","value":true,"kind":"delivery_failure","status":503}`, "deliver/a", state.ClassDeliveryFailure},
		{`{"node":"orion","key":"deliver/b","value":true,"kind":"delivery_failure","status":0}`, "deliver/b", state.ClassDeliveryFailure},
		{`{"node":"orion","key":"deliver/c","value":true,"kind":"delivery_failure"}`, "deliver/c", state.ClassDeliveryFailure},
		{`{"node":"orion","key":"deliver/d","value":true,"kind":"delivery_failure","status":403}`, "deliver/d", ""},
		{`{"node":"orion","key":"http","value":1,"nodes":["petrel","tern","petrel"]}`, "http", ""},
	} {
		if w := post(h, tok, c.body); w.Code != 202 {
			t.Fatalf("%s: %d %s", c.body, w.Code, w.Body.String())
		}
		if got := item(c.key).Class; got != c.class {
			t.Errorf("%s: class %q, want %q", c.key, got, c.class)
		}
	}
	if n := item("http").Nodes; len(n) != 2 || n[0] != "petrel" || n[1] != "tern" {
		t.Fatalf("nodes %v", n)
	}
	// A later entry without marks clears them.
	post(h, tok, `{"node":"orion","key":"http","value":0}`)
	post(h, tok, `{"node":"orion","key":"deliver/a","value":false}`)
	if item("http").Nodes != nil || item("deliver/a").Class != "" {
		t.Fatalf("marks kept: %+v %+v", item("http"), item("deliver/a"))
	}
}
