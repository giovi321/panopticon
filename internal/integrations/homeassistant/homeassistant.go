// Package homeassistant is the home_assistant integration type: Home
// Assistant as the hub for every source Panopticon has no direct
// connection to (decision 44.1). It keeps one websocket open, reads the
// area, device and entity registries, follows the selected entities' states
// and serves the recorder's history to rule tests.
//
// Entities of the server-status agent (unique_id starting server-status-,
// or on a device whose identifiers do) are never ingested: Panopticon reads
// the agent directly. A device becomes a node only through the framework's
// bindings, so a device that matches a node another source reports waits
// in the inbox instead of making a second node (decision 43.5).
package homeassistant

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/haclient"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/topo"
)

// ID is the type id.
const ID = "home_assistant"

// KeyPrefix is the type's item key prefix: "ha/<entity>" for the first
// instance, "ha/<instance id>/<entity>" for a later one.
const KeyPrefix = "ha"

// WarnEntities is the selection size the picker warns above: each entity
// is a live item.
const WarnEntities = 2000

// Timing of the connection (spec 6.2).
const (
	pingEvery    = 30 * time.Second
	pongWithin   = 10 * time.Second
	refreshAfter = 5 * time.Second
	callTimeout  = 30 * time.Second
)

type haType struct{}

func init() { integrations.Register(haType{}) }

func (haType) Manifest() integrations.Manifest {
	return integrations.Manifest{
		ID:            ID,
		Name:          "Home Assistant",
		Description:   "Entities as items: UPS, sensors, updates, anything Home Assistant integrates",
		Version:       "1.0",
		Docs:          "integrations/home-assistant/",
		Mode:          integrations.ModePush,
		Capabilities:  []string{integrations.CapDiscovery, integrations.CapHistory, integrations.CapAvailability, "catalog"},
		KeyPrefix:     KeyPrefix,
		SchemaVersion: 1,
		AutoAdd:       false,
		Merge:         false,
		Icon:          "house",
	}
}

// Selection field keys; the UI's entity picker edits them.
const (
	fInclude  = "include"
	fExclude  = "exclude"
	fEntities = "entities"
	fSkip     = "skip"
	fMap      = "map"
	fHidden   = "include_hidden"
	fDefault  = "default_node"
	fVia      = "via_links"
	fCA       = "tls_ca"
	fPin      = "tls_pin_sha256"
	fInsecure = "tls_insecure"
)

// Widget is the UI control that edits the selection fields.
const Widget = "ha-selection"

func (haType) Schema() integrations.Schema {
	sel := func(key, label, help string) integrations.Field {
		return integrations.Field{Key: key, Label: label, Type: integrations.FieldObject, Group: "Entities", Widget: Widget, Help: help}
	}
	return integrations.Schema{
		URLField: "url",
		Fields: []integrations.Field{
			{Key: "url", Label: "Address", Type: integrations.FieldURL, Required: true, Placeholder: "http://198.51.100.20:8123",
				Help: "The address Panopticon uses, not the one your browser uses"},
			{Key: "token", Label: "Access token", Type: integrations.FieldSecret, Required: true,
				Help: "A long-lived token of a non-admin Home Assistant user made for Panopticon"},
			sel(fInclude, "Include rules", `Entities that match any rule come in, new ones too: [{"domain": "update"}, {"area": "rack"}]`),
			sel(fExclude, "Exclude rules", "Entities that match any rule stay out"),
			sel(fEntities, "Picked entities", "Entity ids that come in whatever the rules say"),
			sel(fSkip, "Left out entities", "Entity ids that stay out whatever the rules say"),
			sel(fMap, "Mapping", `Per entity id: node, key, name, unit, kind, availability`),
			{Key: fHidden, Label: "Rules include hidden and disabled entities", Type: integrations.FieldBool, Default: false,
				Group: "Entities", Widget: Widget},
			{Key: fDefault, Label: "Node for entities without a device", Type: integrations.FieldNode, Group: "Entities", Advanced: true,
				Placeholder: "home-assistant", Help: "An existing map node; empty puts them on a node for this Home Assistant"},
			{Key: fVia, Label: "Draw links from via_device", Type: integrations.FieldBool, Default: false, Group: "Entities", Advanced: true,
				Help: "network_via to the hub, runs_on for Proxmox VE. Off by default: Home Assistant uses via_device loosely"},
			{Key: fCA, Label: "CA certificate", Type: integrations.FieldSecret, Group: "TLS", Advanced: true,
				Help: "A PEM file in secrets_dir/integrations, for an internal CA"},
			{Key: fPin, Label: "Pinned certificate SHA-256", Type: integrations.FieldString, Group: "TLS", Advanced: true,
				Placeholder: "hex of the leaf certificate", Help: "For a self-signed certificate; only the pin is checked"},
			{Key: fInsecure, Label: "Do not verify TLS", Type: integrations.FieldBool, Default: false, Group: "TLS", Advanced: true,
				Help: "Shown as a warning. Prefer a CA or a pin"},
		},
	}
}

func (haType) Validate(cfg integrations.Config) error {
	if cfg.String(integrations.FieldMerge) == "auto" {
		return errors.New("config.merge: a Home Assistant device that matches a map node by name or address always waits in the inbox for a decision")
	}
	if _, err := ParseSelection(cfg); err != nil {
		return err
	}
	if n := cfg.String(fDefault); n != "" {
		if err := topo.ValidID(n); err != nil {
			return fmt.Errorf("config.%s: %v", fDefault, err)
		}
	}
	if pin := strings.ToLower(strings.ReplaceAll(cfg.String(fPin), ":", "")); pin != "" {
		if b, err := hex.DecodeString(pin); err != nil || len(b) != 32 {
			return fmt.Errorf("config.%s: 64 hex digits, colons allowed", fPin)
		}
	}
	return nil
}

// client builds the shared Home Assistant client over the guarded dialer.
func client(cfg integrations.Config, env integrations.Env) (*haclient.Client, error) {
	o := integrations.TLSOptions{Insecure: cfg.Bool(fInsecure), PinSHA256: cfg.String(fPin)}
	if ca := env.Secrets[fCA]; ca != "" {
		o.CAPEM = []byte(ca)
	}
	tc, err := o.Config()
	if err != nil {
		return nil, err
	}
	httpc := env.HTTP
	if env.NewHTTP != nil {
		httpc = env.NewHTTP(o)
	}
	return haclient.New(haclient.Options{URL: cfg.String("url"), Token: env.Secrets["token"], Dial: env.Dial, TLS: tc, HTTP: httpc,
		Timeout: 15 * time.Second, MaxMessage: integrations.MaxMessage, Log: env.Log})
}

// explain turns a connection error into a sentence with the fix.
func explain(err error) string {
	switch {
	case errors.Is(err, haclient.ErrAuth):
		return "Home Assistant refused the token. Create a new long-lived token for the Panopticon user and set it on the Panopticon host."
	case errors.Is(err, integrations.ErrRefused):
		return err.Error() + "."
	}
	return "Home Assistant did not answer: " + err.Error() + ". Check the address and that Panopticon can reach it."
}

func (haType) Test(ctx context.Context, cfg integrations.Config, env integrations.Env) integrations.TestResult {
	cl, err := client(cfg, env)
	if err != nil {
		return integrations.TestResult{OK: false, Summary: err.Error()}
	}
	conn, err := cl.Connect(ctx)
	if err != nil {
		return integrations.TestResult{OK: false, Summary: explain(err)}
	}
	defer conn.Close()
	m, err := load(ctx, conn)
	if err != nil {
		return integrations.TestResult{OK: false, Summary: "Home Assistant answered but could not be read: " + err.Error()}
	}
	domains := map[string]bool{}
	n, agent := 0, 0
	for _, e := range m.entities {
		if m.entry(e).Agent {
			agent++
			continue
		}
		n++
		domains[domainOf(e.EntityID)] = true
	}
	sum := fmt.Sprintf("Home Assistant %s answered with %d entities in %d domains", m.version, n, len(domains))
	if agent > 0 {
		sum += fmt.Sprintf(", besides %d of the server-status agent, which Panopticon reads directly", agent)
	}
	sum += "."
	if m.fallback != "" {
		sum += " " + m.fallback + "."
	}
	return integrations.TestResult{OK: true, Version: m.version, Summary: sum,
		Counts: map[string]int{"entities": n, "domains": len(domains), "devices": len(m.devices), "areas": len(m.areas), "agent": agent}}
}

func (haType) New(cfg integrations.Config, env integrations.Env) (integrations.Instance, error) {
	sel, err := ParseSelection(cfg)
	if err != nil {
		return nil, err
	}
	cl, err := client(cfg, env)
	if err != nil {
		return nil, err
	}
	return &instance{env: env, client: cl, sel: sel, defaultNode: cfg.String(fDefault), via: cfg.Bool(fVia)}, nil
}

// CatalogArea, CatalogDevice and CatalogEntity are the picker's view of the
// registries.
type CatalogArea struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type CatalogDevice struct {
	ID           string `json:"id"`
	Ext          string `json:"ext"`
	Name         string `json:"name"`
	Area         string `json:"area,omitempty"`
	Manufacturer string `json:"manufacturer,omitempty"`
	Model        string `json:"model,omitempty"`
	Platform     string `json:"platform,omitempty"`
	Kind         string `json:"kind"`
	Via          string `json:"via,omitempty"`
	Agent        bool   `json:"agent,omitempty"`
}

type CatalogEntity struct {
	Entry
	Ext   string `json:"ext"`
	Name  string `json:"name"`
	Unit  string `json:"unit,omitempty"`
	State string `json:"state,omitempty"`
	// Kind is the item kind the entity gets without an override.
	Kind string `json:"kind"`
}

// CatalogData is the picker's catalogue.
type CatalogData struct {
	Version  string          `json:"version"`
	Fallback string          `json:"fallback,omitempty"`
	Limit    int             `json:"limit"`
	Areas    []CatalogArea   `json:"areas"`
	Devices  []CatalogDevice `json:"devices"`
	Entities []CatalogEntity `json:"entities"`
}

func (m *model) catalog() (CatalogData, []integrations.ExtNode) {
	d := CatalogData{Version: m.version, Fallback: m.fallback, Limit: WarnEntities, Areas: []CatalogArea{}, Devices: []CatalogDevice{}, Entities: []CatalogEntity{}}
	for _, a := range m.areas {
		d.Areas = append(d.Areas, CatalogArea{ID: a.AreaID, Name: a.Name})
	}
	sort.Slice(d.Areas, func(i, j int) bool { return d.Areas[i].Name < d.Areas[j].Name })
	used := map[string]bool{}
	for _, e := range m.entities {
		en := m.entry(e)
		st := m.states[e.EntityID]
		name := attrString(st, "friendly_name")
		if name == "" {
			name = e.Name
		}
		if name == "" {
			name = e.OriginalName
		}
		d.Entities = append(d.Entities, CatalogEntity{Entry: en, Ext: EntityExt(e.EntityID), Name: name,
			Unit: attrString(st, "unit_of_measurement"), State: st.State, Kind: kindOf(e.EntityID, st)})
		if e.DeviceID != "" && !en.Agent {
			used[e.DeviceID] = true
		}
	}
	var nodes []integrations.ExtNode
	for _, dv := range m.devices {
		n := m.deviceNode(dv.ID)
		d.Devices = append(d.Devices, CatalogDevice{ID: dv.ID, Ext: n.Ext, Name: n.Name, Area: dv.AreaID, Manufacturer: dv.Manufacturer,
			Model: dv.Model, Platform: m.platform[dv.ID], Kind: n.Kind, Via: dv.ViaDeviceID, Agent: m.agentDev[dv.ID]})
		if used[dv.ID] {
			nodes = append(nodes, n)
		}
	}
	sort.Slice(d.Devices, func(i, j int) bool { return d.Devices[i].Name < d.Devices[j].Name })
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Ext < nodes[j].Ext })
	nodes = append(nodes, instanceNode())
	return d, nodes
}

// Catalog lists the areas, devices and entities for the picker, with the
// node each device would go to.
func (haType) Catalog(ctx context.Context, cfg integrations.Config, env integrations.Env) (integrations.Catalog, error) {
	cl, err := client(cfg, env)
	if err != nil {
		return integrations.Catalog{}, err
	}
	conn, err := cl.Connect(ctx)
	if err != nil {
		return integrations.Catalog{}, errors.New(explain(err))
	}
	defer conn.Close()
	m, err := load(ctx, conn)
	if err != nil {
		return integrations.Catalog{}, err
	}
	d, nodes := m.catalog()
	return integrations.Catalog{Nodes: nodes, Data: d}, nil
}
