package settings

import (
	"encoding/json"
	"testing"

	"github.com/giovi321/panopticon/internal/store"
)

func TestWithActorSurvivesLaterSaves(t *testing.T) {
	f, src := loadFile(t, "")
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
	f, src := loadFile(t, "triage: {webhook: {enabled: true, url: 'https://host1.example.net/hook', secret_env: WH}}\n")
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
	f, src := loadFile(t, "mqtt: {broker: 'tcp://host1:1883', username: u, password_env: PW}\n")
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
	if e2.Config.MQTT.Password != "one" {
		t.Errorf("running config took the new secret: %q", e2.Config.MQTT.Password)
	}
	// The mark survives a later save on another key.
	e3, err := Candidate(e2, "data", map[string]json.RawMessage{"storage.snapshot.keep": json.RawMessage(`30`)})
	if err != nil {
		t.Fatal(err)
	}
	if !e3.Values["mqtt.password_env"].RestartPending {
		t.Error("pending mark lost on a later save")
	}
	if e3.Config.MQTT.Password != "one" {
		t.Errorf("a later save moved the new secret in: %q", e3.Config.MQTT.Password)
	}
	// Restoring the old secret clears the mark.
	table["mqtt.password_env"] = "one"
	e4, err := Refresh(e3, "mqtt.password_env")
	if err != nil {
		t.Fatal(err)
	}
	if e4.Values["mqtt.password_env"].RestartPending {
		t.Error("mark kept after the old secret was restored")
	}
}

// A stored secret the environment shadows changes nothing at a restart, so it
// is not marked.
func TestShadowedRestartSecretIsNotPending(t *testing.T) {
	f, src := loadFile(t, "mqtt: {broker: 'tcp://host1:1883', username: u, password_env: PW}\n")
	table := fakeSecrets{"mqtt.password_env": "one"}
	e, err := Resolve(f, src, envOf(map[string]string{"PW": "from-env"}), nil, table.open)
	if err != nil {
		t.Fatal(err)
	}
	table["mqtt.password_env"] = "two"
	e2, err := Refresh(e, "mqtt.password_env")
	if err != nil {
		t.Fatal(err)
	}
	if v := e2.Values["mqtt.password_env"]; v.RestartPending || e2.Config.MQTT.Password != "from-env" {
		t.Errorf("shadowed secret: %+v %q", v, e2.Config.MQTT.Password)
	}
}

// Clearing a restart-class secret that was never stored marks nothing.
func TestClearingUnstoredRestartSecretIsNotPending(t *testing.T) {
	f, src := loadFile(t, "")
	e, err := Resolve(f, src, envOf(nil), nil, fakeSecrets{}.open)
	if err != nil {
		t.Fatal(err)
	}
	e2, err := Refresh(e, "mqtt.password_env")
	if err != nil {
		t.Fatal(err)
	}
	for k := range restartSecrets {
		if e2.Values[k].RestartPending {
			t.Errorf("%s marked", k)
		}
	}
}

// Every restart-class secret key has a reader for the secret the config
// holds, so it can be held back until the restart.
func TestEveryRestartSecretIsHeldBack(t *testing.T) {
	for _, k := range keys {
		_, ok := restartSecrets[k.Path]
		if want := k.Secret && k.Class == Restart; ok != want {
			t.Errorf("%s: reader %v, restart-class secret %v", k.Path, ok, want)
		}
	}
}

// The sign-in client secret is read from the secrets table like any other
// secret, once the OIDC values it belongs to are set.
func TestSignInSecretReadsStoredRow(t *testing.T) {
	f, src := loadFile(t, "")
	table := fakeSecrets{"auth.oidc.client_secret_env": "stored-client-secret"}
	rows := []store.StoredSetting{row("auth.oidc.issuer", `"https://id.example.net"`)}
	e, err := Resolve(f, src, envOf(map[string]string{"PANOPTICON_AUTH_MODE": "local"}), rows, table.open)
	if err != nil {
		t.Fatal(err)
	}
	if v := e.Values["auth.oidc.client_secret_env"]; v.Source != "db" || v.Unreadable {
		t.Errorf("stored sign-in secret: %+v", v)
	}
	if e.Config.Auth.OIDC == nil || e.Config.Auth.OIDC.ClientSecret != "stored-client-secret" {
		t.Errorf("stored value did not reach the config: %+v", e.Config.Auth.OIDC)
	}
}
