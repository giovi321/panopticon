package api_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

func untilIn(r *rig, d time.Duration) string { return r.now.Add(d).UTC().Format(time.RFC3339) }

func TestHoldsOverTheAPI(t *testing.T) {
	r := newRig(t, nil)
	id := r.raise()
	r.st.EnsureNode("other", "host", "t")

	w := r.do("PUT", "/api/holds/orion", fmt.Sprintf(`{"until":%q,"note":"unplugged"}`, untilIn(r, 72*time.Hour)))
	r.want(w, 200)
	h := decode[engine.Hold](t, w)
	if h.Node != "orion" || h.Note != "unplugged" || h.Source != "web" {
		t.Fatalf("hold = %+v", h)
	}

	list := decode[[]engine.Hold](t, r.do("GET", "/api/holds", ""))
	if len(list) != 1 || list[0].Node != "orion" || list[0].Source != "web" {
		t.Fatalf("list = %+v", list)
	}

	var view struct {
		Nodes []struct {
			ID        string    `json:"id"`
			HeldUntil time.Time `json:"heldUntil"`
		} `json:"nodes"`
	}
	w = r.do("GET", "/api/map", "")
	r.want(w, 200)
	view = decode[struct {
		Nodes []struct {
			ID        string    `json:"id"`
			HeldUntil time.Time `json:"heldUntil"`
		} `json:"nodes"`
	}](t, w)
	held := 0
	for _, n := range view.Nodes {
		if n.ID == "orion" {
			if !n.HeldUntil.Equal(h.Until) {
				t.Errorf("map heldUntil = %v, want %v", n.HeldUntil, h.Until)
			}
			held++
		} else if !n.HeldUntil.IsZero() {
			t.Errorf("node %s has heldUntil", n.ID)
		}
	}
	if held != 1 || strings.Contains(w.Body.String(), `"heldUntil":"0001`) {
		t.Fatalf("map body %s", w.Body.String())
	}

	p := decode[map[string]any](t, r.do("GET", "/api/issues/L"+itoa(id), ""))
	if p["heldUntil"] == nil || p["heldUntil"] == "" {
		t.Fatalf("issue lacks heldUntil: %+v", p)
	}

	r.want(r.do("DELETE", "/api/holds/orion", ""), 204)
	r.want(r.do("DELETE", "/api/holds/orion", ""), 404)
	if l := decode[[]engine.Hold](t, r.do("GET", "/api/holds", "")); len(l) != 0 {
		t.Fatalf("list after delete = %+v", l)
	}
}

func TestHoldValidationIs400(t *testing.T) {
	r := newRig(t, nil)
	r.st.EnsureNode("orion", "host", "t")
	ok := untilIn(r, time.Hour)
	cases := []struct{ name, body string }{
		{"missing until", `{"note":"x"}`},
		{"not RFC 3339", `{"until":"tomorrow"}`},
		{"past", fmt.Sprintf(`{"until":%q}`, untilIn(r, -time.Hour))},
		{"367 days", fmt.Sprintf(`{"until":%q}`, untilIn(r, 367*24*time.Hour))},
		{"long note", fmt.Sprintf(`{"until":%q,"note":%q}`, ok, strings.Repeat("a", 501))},
		{"unknown field", fmt.Sprintf(`{"until":%q,"foo":1}`, ok)},
	}
	for _, c := range cases {
		w := r.do("PUT", "/api/holds/orion", c.body)
		if w.Code != 400 || !strings.Contains(w.Body.String(), `"error"`) {
			t.Errorf("%s: %d %s, want 400 with error", c.name, w.Code, w.Body.String())
		}
	}
	r.want(r.do("PUT", "/api/holds/nope", fmt.Sprintf(`{"until":%q}`, ok)), 404)
}
