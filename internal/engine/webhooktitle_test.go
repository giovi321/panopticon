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
		"message":       {hookItem("webhook/recorder/failing", "x", `{"message":"  boom  "}`), "boom"},
		"other item":    {hookItem("cpu/load", "x", `{"message":"boom"}`), ""},
		"no attributes": {hookItem("webhook/recorder/failing", "x", ``), ""},
		"bad json":      {hookItem("webhook/recorder/failing", "x", `{"message":`), ""},
		"no message":    {hookItem("webhook/recorder/failing", "x", `{"other":1}`), ""},
		"not a string":  {hookItem("webhook/recorder/failing", "x", `{"message":5}`), ""},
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
		"prefixes host":      {state.Node{ID: "n1", Name: "Host1"}, hookItem("webhook/p/failing", "Recorder", msg), "Host1 Recorder: sync failed", true},
		"name has host":      {state.Node{ID: "n1", Name: "Recorder"}, hookItem("webhook/p/failing", "recorder sync", msg), "recorder sync: sync failed", true},
		"host falls to id":   {state.Node{ID: "n1"}, hookItem("webhook/p/failing", "Recorder", msg), "n1 Recorder: sync failed", true},
		"name falls to key":  {state.Node{ID: "n1", Name: "Host1"}, hookItem("webhook/p/failing", "", msg), "Host1 webhook/p/failing: sync failed", true},
		"no message":         {state.Node{ID: "n1"}, hookItem("webhook/p/failing", "Recorder", `{}`), "", false},
		"not a webhook item": {state.Node{ID: "n1"}, hookItem("cpu", "CPU", msg), "", false},
	} {
		got, ok := webhookTitle(c.n, c.it)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: (%q, %v), want (%q, %v)", name, got, ok, c.want, c.ok)
		}
	}
}
