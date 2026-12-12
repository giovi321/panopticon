package settings

import (
	"encoding/json"
	"testing"
)

func TestWithActorSurvivesLaterSaves(t *testing.T) {
	f, src := loadFile(t, "", nil)
	e, err := Resolve(f, src, envOf(nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	const keep, at = "storage.snapshot.keep", "storage.snapshot.at"
	e1, err := Candidate(e, "data", map[string]json.RawMessage{keep: json.RawMessage(`30`)})
	if err != nil {
		t.Fatal(err)
	}
	e1 = e1.WithActor("alex", keep)
	e2, err := Candidate(e1, "data", map[string]json.RawMessage{at: json.RawMessage(`"04:00"`)})
	if err != nil {
		t.Fatal(err)
	}
	e2 = e2.WithActor("ann", at)
	if v := e2.Values[keep]; v.UpdatedBy != "alex" || v.Source != "db" {
		t.Errorf("first key after a later save: %+v", v)
	}
	if v := e2.Values[at]; v.UpdatedBy != "ann" {
		t.Errorf("second key: %+v", v)
	}
	e3, err := Clear(e2, at)
	if err != nil {
		t.Fatal(err)
	}
	if v := e3.Values[keep]; v.UpdatedBy != "alex" {
		t.Errorf("first key after a clear: %+v", v)
	}
}

func TestRefreshReadsChangedSecret(t *testing.T) {
	f, src := loadFile(t, "triage: {webhook: {enabled: true, url: 'https://host1.example.net/hook', secret_env: WH}}\n", map[string]string{"WH": "x"})
	table := fakeSecrets{secretKey: "one"}
	e, err := Resolve(f, src, envOf(nil), nil, table.open)
	if err != nil {
		t.Fatal(err)
	}
	table[secretKey] = "two"
	e2, err := Refresh(e, secretKey)
	if err != nil {
		t.Fatal(err)
	}
	if e2.Config.Triage.Webhook.Secret != "two" {
		t.Errorf("hot secret = %q", e2.Config.Triage.Webhook.Secret)
	}
	if e2.Values[secretKey].RestartPending {
		t.Error("a hot key is not restart pending")
	}
}

func TestRefreshMarksRestartSecretPending(t *testing.T) {
	f, src := loadFile(t, "mqtt: {broker: 'tcp://host1:1883', username: u, password_env: PW}\n", map[string]string{"PW": "x"})
	table := fakeSecrets{"mqtt.password_env": "one"}
	e, err := Resolve(f, src, envOf(nil), nil, table.open)
	if err != nil {
		t.Fatal(err)
	}
	if e.Values["mqtt.password_env"].RestartPending {
		t.Fatal("pending before any change")
	}
	table["mqtt.password_env"] = "two"
	e2, err := Refresh(e, "mqtt.password_env")
	if err != nil {
		t.Fatal(err)
	}
	if !e2.Values["mqtt.password_env"].RestartPending {
		t.Error("a restart-class secret change is not marked pending")
	}
	// The mark survives a later save on another key.
	e3, err := Candidate(e2, "data", map[string]json.RawMessage{"storage.snapshot.keep": json.RawMessage(`30`)})
	if err != nil {
		t.Fatal(err)
	}
	if !e3.Values["mqtt.password_env"].RestartPending {
		t.Error("pending mark lost on a later save")
	}
}
