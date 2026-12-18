package engine

import (
	"encoding/json"
	"testing"

	"github.com/giovi321/panopticon/internal/state"
)

func hookItem(key, name, attrs string) state.Item {
	return state.Item{Key: key, Name: name, Attributes: json.RawMessage(attrs)}
}

func TestWebhookMessage(t *testing.T) {
	for name, c := range map[string]struct {
		it   state.Item
		want string
	}{
		"message":       {hookItem("webhook/plaud/failing", "x", `{"message":"  boom  "}`), "boom"},
		"other item":    {hookItem("cpu/load", "x", `{"message":"boom"}`), ""},
		"no attributes": {hookItem("webhook/plaud/failing", "x", ``), ""},
		"bad json":      {hookItem("webhook/plaud/failing", "x", `{"message":`), ""},
		"no message":    {hookItem("webhook/plaud/failing", "x", `{"other":1}`), ""},
		"not a string":  {hookItem("webhook/plaud/failing", "x", `{"message":5}`), ""},
	} {
		if got := webhookMessage(c.it); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestWebhookTitle(t *testing.T) {
	msg := `{"message":"sync failed"}`
	for name, c := range map[string]struct {
		n    state.Node
		it   state.Item
		want string
		ok   bool
	}{
		"prefixes host":      {state.Node{ID: "n1", Name: "GC01"}, hookItem("webhook/p/failing", "Plaud", msg), "GC01 Plaud: sync failed", true},
		"name has host":      {state.Node{ID: "n1", Name: "Plaud"}, hookItem("webhook/p/failing", "plaud sync", msg), "plaud sync: sync failed", true},
		"host falls to id":   {state.Node{ID: "n1"}, hookItem("webhook/p/failing", "Plaud", msg), "n1 Plaud: sync failed", true},
		"name falls to key":  {state.Node{ID: "n1", Name: "GC01"}, hookItem("webhook/p/failing", "", msg), "GC01 webhook/p/failing: sync failed", true},
		"no message":         {state.Node{ID: "n1"}, hookItem("webhook/p/failing", "Plaud", `{}`), "", false},
		"not a webhook item": {state.Node{ID: "n1"}, hookItem("cpu", "CPU", msg), "", false},
	} {
		got, ok := webhookTitle(c.n, c.it)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: (%q, %v), want (%q, %v)", name, got, ok, c.want, c.ok)
		}
	}
}
