package declarative_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/declarative"
	"github.com/giovi321/panopticon/internal/integrations/inttest"
	"github.com/giovi321/panopticon/internal/integrations/mqttbroker"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// startFile starts a manager over an empty store with the given config-file
// instances and returns its start error.
func startFile(t *testing.T, file ...integrations.FileInstance) (*integrations.Manager, error) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	st := state.New(func() time.Time { return inttest.T0 }, time.Minute)
	m := integrations.New(integrations.Options{Repo: db, State: st, Clock: integrations.NewFakeClock(inttest.T0), File: file})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); m.Wait() })
	m.SetMQTTBrokers(func(string) integrations.MQTTBus { return newBus() })
	return m, m.Start(ctx)
}

func fileBroker(id string) integrations.FileInstance {
	return integrations.FileInstance{ID: id, Type: mqttbroker.ID, Enabled: true,
		Config: integrations.Config{"broker": "tcp://host1:1883", "agents": false}}
}

func fileJSON(id, broker string) integrations.FileInstance {
	return integrations.FileInstance{ID: id, Type: declarative.MQTTID, Enabled: true,
		Config: integrations.Config{"broker": broker, "topic": "zigbee2mqtt/+", "nodes": mqttNodes()}}
}

func TestFileMQTTJSONMayPrecedeItsBroker(t *testing.T) {
	m, err := startFile(t, fileJSON("z2m", "edge"), fileBroker("edge"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := m.Get("z2m"); err != nil {
		t.Fatal(err)
	}
}

func TestFileMQTTJSONWithAMissingBrokerStarts(t *testing.T) {
	m, err := startFile(t, fileJSON("z2m", "gone"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := m.Get("z2m"); err != nil {
		t.Fatal(err)
	}
}
