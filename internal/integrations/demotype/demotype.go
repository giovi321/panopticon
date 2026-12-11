// Package demotype is a small integration type that reaches no network.
// It is registered only with -demo, so the Settings > Integrations screens
// can be shown before a real integration is built, and tests use it as a
// stand-in.
package demotype

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
)

// ID is the type id.
const ID = "demo"

type demoType struct{}

var once sync.Once

// Register adds the demo type; safe to call more than once.
func Register() { once.Do(func() { integrations.Register(demoType{}) }) }

func (demoType) Manifest() integrations.Manifest {
	return integrations.Manifest{
		ID:            ID,
		Name:          "Demo source",
		Description:   "Invented sensors for trying the screens; reaches no network",
		Version:       "1.0",
		Mode:          integrations.ModePoll,
		Capabilities:  []string{integrations.CapDiscovery},
		KeyPrefix:     "demo",
		SchemaVersion: 1,
		Interval:      30 * time.Second,
		AutoAdd:       true,
		Merge:         true,
		Icon:          "flask-conical",
	}
}

func (demoType) Schema() integrations.Schema {
	return integrations.Schema{
		URLField: "url",
		Fields: []integrations.Field{
			{Key: "url", Label: "Address", Type: integrations.FieldURL, Required: true, Default: "http://demo.invalid",
				Placeholder: "http://demo.invalid", Help: "Not contacted; the secret is bound to its host as for a real source"},
			{Key: "token", Label: "Access token", Type: integrations.FieldSecret,
				Help: "A reference to a variable or a file on the Panopticon host; optional here"},
			{Key: "devices", Label: "Devices", Type: integrations.FieldInt, Default: 3.0, Min: integrations.IntRef(1), Max: integrations.IntRef(12),
				Help: "How many invented sensors it reports"},
			{Key: "fail", Label: "Refuse every connection", Type: integrations.FieldBool, Default: false,
				Help: "Shows how a broken source looks"},
		},
	}
}

func (demoType) Validate(cfg integrations.Config) error { return nil }

func (demoType) Test(ctx context.Context, cfg integrations.Config, env integrations.Env) integrations.TestResult {
	if cfg.Bool("fail") {
		return integrations.TestResult{OK: false,
			Summary: "The demo source refused the connection because \"Refuse every connection\" is on. Switch it off and test again."}
	}
	n := cfg.Int("devices", 3)
	return integrations.TestResult{OK: true, Version: "1.0",
		Summary: fmt.Sprintf("Demo source 1.0 answered with %d devices and %d values.", n, 2*n),
		Counts:  map[string]int{"devices": n, "values": 2 * n}}
}

func (demoType) New(cfg integrations.Config, env integrations.Env) (integrations.Instance, error) {
	return &instance{cfg: cfg, env: env}, nil
}

type instance struct {
	cfg integrations.Config
	env integrations.Env
}

func (i *instance) devices() []integrations.ExtNode {
	n := i.cfg.Int("devices", 3)
	out := make([]integrations.ExtNode, n)
	for d := range n {
		out[d] = integrations.ExtNode{Ext: "dev" + strconv.Itoa(d+1), Name: fmt.Sprintf("%s sensor %d", i.env.ID, d+1), Kind: "device",
			Tags: []string{"demo"}}
	}
	return out
}

func (i *instance) Run(ctx context.Context, sink integrations.Sink) error {
	if i.cfg.Bool("fail") {
		return errors.New("connection refused by the demo source (\"Refuse every connection\" is on)")
	}
	now := i.env.Clock.Now()
	phase := float64(now.Unix()%3600) / 3600 * 2 * math.Pi
	for d, n := range i.devices() {
		sink.Node(n)
		temp := 21 + 4*math.Sin(phase+float64(d))
		sink.Item(integrations.ExtValue{Node: n.Ext, Key: "temperature", Name: "Temperature", Unit: "°C", Kind: "number",
			Raw: strconv.FormatFloat(math.Round(temp*10)/10, 'f', 1, 64), At: now})
		sink.Item(integrations.ExtValue{Node: n.Ext, Key: "battery", Name: "Battery", Unit: "%", Kind: "number",
			Raw: strconv.Itoa(100 - 7*d), At: now})
		sink.Availability(n.Ext, true)
	}
	sink.Complete("", now)
	return nil
}

func (i *instance) Discover(ctx context.Context) (integrations.Inventory, error) {
	return integrations.Inventory{Nodes: i.devices()}, nil
}

func (i *instance) Health() integrations.InstanceHealth { return integrations.InstanceHealth{} }

func (i *instance) Close(ctx context.Context) error { return nil }
