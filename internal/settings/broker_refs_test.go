package settings

import (
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/brokerref"
	"github.com/giovi321/panopticon/internal/store"
)

// A saved row that names a broker which is not an MQTT broker integration is
// refused when it is saved, with a message that names the row and the field;
// an empty broker (the default) and a known one are saved.
func TestSavedRowsRefuseAMissingBroker(t *testing.T) {
	brokerref.SetCheck(func(id string) bool { return id == "edge" })
	t.Cleanup(func() { brokerref.SetCheck(nil) })
	e := mustStart(t, "", aiEnv, nil, nil)
	want := `broker "nope" is not an MQTT broker integration`
	for name, c := range map[string]struct{ list, row, field string }{
		"mqtt channel": {"channels", `{"id":"bus","type":"mqtt","settings":{"broker":"nope"}}`, "settings.broker"},
		"mqtt target":  {"ai.targets", `{"id":"m1","type":"mqtt","enabled":false,"mqtt":{"prefix":"homelab/triage","broker":"nope"}}`, "mqtt.broker"},
		"enabled mqtt": {"ai.targets", `{"id":"m1","type":"mqtt","enabled":true,"mqtt":{"prefix":"homelab/triage","broker":"nope"}}`, "mqtt.broker"},
	} {
		_, _, err := CandidateList(e, c.list, rawRows(c.row))
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), c.field) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	for name, c := range map[string]struct{ list, row string }{
		"channel on the default": {"channels", `{"id":"bus","type":"mqtt"}`},
		"channel on a broker":    {"channels", `{"id":"bus","type":"mqtt","settings":{"broker":"edge"}}`},
		"target on the default":  {"ai.targets", `{"id":"m1","type":"mqtt","enabled":true,"mqtt":{"prefix":"homelab/triage"}}`},
		"target on a broker":     {"ai.targets", `{"id":"m1","type":"mqtt","enabled":true,"mqtt":{"prefix":"homelab/triage","broker":"edge"}}`},
	} {
		next, _, err := CandidateList(e, c.list, rawRows(c.row))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if c.list == "ai.targets" && strings.Contains(c.row, `"edge"`) && next.Config.AI.Targets[0].MQTT.Broker != "edge" {
			t.Errorf("%s: broker not kept: %+v", name, next.Config.AI.Targets[0].MQTT)
		}
	}
	// A channel of another type with a broker-looking setting is not checked.
	if _, _, err := CandidateList(e, "channels", rawRows(`{"id":"wh","type":"webhook","settings":{"url":"https://host1.example.net/x","secret_env":"env:PANOPTICON_INT_WH","broker":"nope"}}`)); err != nil &&
		strings.Contains(err.Error(), want) {
		t.Errorf("a webhook channel was checked as a broker user: %v", err)
	}
}

// Rows already saved are read back even when their broker is gone, so
// deleting a broker never makes a row unreadable; the consumer reports it.
func TestStoredRowWithGoneBrokerStillLoads(t *testing.T) {
	brokerref.SetCheck(func(string) bool { return false })
	t.Cleanup(func() { brokerref.SetCheck(nil) })
	e, err := startLists(t, "", aiEnv, map[string][]store.ListRow{"channels": {
		lrowOf("bus", `{"id":"bus","type":"mqtt","settings":{"broker":"edge"}}`),
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Config.Channels) != 1 || e.Config.Channels[0].ID != "bus" || len(e.BadLists()) != 0 {
		t.Fatalf("the saved channel was dropped when its broker went away: %+v %v", e.Config.Channels, e.BadLists())
	}
	if _, _, err := CandidateList(e, "channels", rawRows(`{"id":"bus","type":"mqtt","settings":{"broker":"edge"}}`)); err == nil {
		t.Fatal("saving it again must be refused")
	}
}

// The old triage.mqtt.broker key is checked the same way.
func TestLegacyTargetBrokerKey(t *testing.T) {
	brokerref.SetCheck(func(id string) bool { return id == "edge" })
	t.Cleanup(func() { brokerref.SetCheck(nil) })
	k, ok := Lookup("triage.mqtt.broker")
	if !ok {
		t.Fatal("triage.mqtt.broker is not a setting")
	}
	if err := check(k, "edge"); err != nil {
		t.Fatal(err)
	}
	if err := check(k, ""); err != nil {
		t.Fatal(err)
	}
	if err := check(k, "nope"); err == nil || !strings.Contains(err.Error(), `broker "nope" is not an MQTT broker integration`) {
		t.Fatalf("got %v", err)
	}
}
