package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/store"
)

type pubNone struct{}

func (pubNone) Publish(string, []byte, bool) error { return nil }

// A channel saved in Settings that cannot be built never stops the start: it
// is left out and logged. A channel of the config file still stops it.
func TestBuildChannelSkipsSavedChannelAtStart(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	tg := config.Channel{ID: "tg", Type: "telegram", Secrets: map[string]string{"token": "t"}} // no chat_id
	_, ok, err := buildChannel(tg, channels.Fixed(pubNone{}), nil, true, map[string]bool{"tg": true}, log)
	if err != nil || ok {
		t.Fatalf("saved channel: ok %v, err %v", ok, err)
	}
	if !strings.Contains(buf.String(), "channel not applied") || !strings.Contains(buf.String(), "chat_id") {
		t.Errorf("not reported: %s", buf.String())
	}
	if _, _, err := buildChannel(tg, channels.Fixed(pubNone{}), nil, true, nil, log); err == nil {
		t.Error("a channel of the file that cannot be built did not stop the start")
	}
	if _, ok, err := buildChannel(config.Channel{ID: "bus", Type: "mqtt"}, channels.Fixed(pubNone{}), nil, true, nil, log); err != nil || !ok {
		t.Errorf("good channel: ok %v, err %v", ok, err)
	}
}

// The start path end to end: saved rows, one of which cannot be built, resolve
// without error, the unusable one is reported, and the rest build.
func TestStartWithSavedChannelThatCannotBeBuilt(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("auth: {mode: none}\nmqtt: {broker: 'tcp://host1:1883'}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, src, err := config.LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	row := func(id, cfg string) store.ListRow {
		return store.ListRow{ID: id, Config: json.RawMessage(cfg), ManagedBy: "ui"}
	}
	lists := map[string][]store.ListRow{"channels": {
		row("tg", `{"id":"tg","type":"telegram","settings":{"token_env":"env:PANOPTICON_INT_TG"}}`),
		row("bus", `{"id":"bus","type":"mqtt"}`),
	}}
	env := func(k string) string { return map[string]string{"PANOPTICON_INT_TG": "tok"}[k] }
	eff, err := settings.Resolve(f, src, env, nil, nil, settings.WithLists(lists))
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if got := eff.BadLists(); len(got) != 1 || got[0] != "channels[tg]" {
		t.Fatalf("reported = %v", got)
	}
	saved := savedChannelIDs(&eff)
	var specs []channels.Spec
	for _, c := range eff.Config.Channels {
		s, ok, err := buildChannel(c, channels.Fixed(pubNone{}), nil, true, saved, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatalf("build: %v", err)
		}
		if ok {
			specs = append(specs, s)
		}
	}
	if len(specs) != 1 || specs[0].ID != "bus" {
		t.Errorf("specs = %+v", specs)
	}
}
