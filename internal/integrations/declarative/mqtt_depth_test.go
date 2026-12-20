package declarative_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/integrations/declarative"
	"github.com/giovi321/panopticon/internal/integrations/inttest"
)

const deepEnv = "PANOPTICON_TEST_DEEP_MQTT"

// A stack overflow is a fatal error that no recover catches, so the deep
// payload runs in a child copy of the test binary and the parent checks that
// the child exits cleanly.
func TestMQTTJSONDeepNestingDoesNotCrash(t *testing.T) {
	if os.Getenv(deepEnv) == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestMQTTJSONDeepNestingDoesNotCrash$", "-test.count=1")
		cmd.Env = append(os.Environ(), deepEnv+"=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			s := string(out)
			if len(s) > 1500 {
				s = s[:1500]
			}
			t.Fatalf("child process died: %v\n%s", err, s)
		}
		return
	}
	r := inttest.New(t, nil)
	bus := newBus()
	r.M.SetMQTT(bus)
	if _, err := r.M.Create(integrations.Input{ID: "z2m", Type: declarative.MQTTID, Config: integrations.Config{
		"topic": "zigbee2mqtt/+", "nodes": mqttNodes()}}, "tester"); err != nil {
		t.Fatal(err)
	}
	r.Eventually("the subscription", func() bool { return bus.watching() == 1 })
	// Deep enough to overflow a 1 GB goroutine stack in a recursive parser.
	bus.publish("zigbee2mqtt/deep", strings.Repeat("[", 40<<20))
	bus.publish("zigbee2mqtt/deep2", strings.Repeat(`{"a":`, 8<<20))
	bus.publish("zigbee2mqtt/hall-sensor", `{"temperature": 21.5}`)
	r.Eventually("the next message", func() bool { _, ok := r.Item("hall-sensor", "mqtt/temperature"); return ok })
}

func TestMQTTJSONNestingLimitKeepsRealPayloads(t *testing.T) {
	r := inttest.New(t, nil)
	bus := newBus()
	r.M.SetMQTT(bus)
	if _, err := r.M.Create(integrations.Input{ID: "z2m", Type: declarative.MQTTID, Config: integrations.Config{
		"topic": "zigbee2mqtt/+", "nodes": mqttNodes()}}, "tester"); err != nil {
		t.Fatal(err)
	}
	r.Eventually("the subscription", func() bool { return bus.watching() == 1 })
	bus.publish("zigbee2mqtt/hall-sensor", `{"temperature": 21.5, "x": {"a": {"b": {"c": [[1,[2]]]}}}}`)
	r.Eventually("the sensor", func() bool { _, ok := r.Item("hall-sensor", "mqtt/temperature"); return ok })
}
