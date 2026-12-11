// Package push is the push integration type: an out-of-process program, in
// any language, declares nodes, links and items by POSTing to
// /api/integrations/{id}/push with the bearer token of an ingest sender.
// The core treats the payload exactly like the sink calls of an in-tree
// type: bindings, the map-wins rule, availability rank and complete
// snapshots all apply.
package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/topo"
)

// ID is the type id.
const ID = "push"

// Limits of one payload.
const (
	MaxNodes = 2000
	MaxLinks = 4000
	MaxItems = 20000
)

type pushType struct{}

func init() { integrations.Register(pushType{}) }

func (pushType) Manifest() integrations.Manifest {
	return integrations.Manifest{
		ID:            ID,
		Name:          "Push",
		Description:   "A program of yours posts nodes, links and values to Panopticon with a sender token",
		Version:       "1.0",
		Docs:          "integrations/push/",
		Mode:          integrations.ModePush,
		Capabilities:  []string{integrations.CapDiscovery, integrations.CapAvailability},
		KeyPrefix:     "push",
		SchemaVersion: 1,
		AutoAdd:       true,
		Merge:         false,
		Icon:          "upload",
	}
}

const (
	fSender = "sender"
	fStale  = "stale_after"
)

func (pushType) Schema() integrations.Schema {
	return integrations.Schema{Fields: []integrations.Field{
		{Key: fSender, Label: "Sender", Type: integrations.FieldString, Required: true, Placeholder: "nas-reporter",
			Help: "The name of an entry under ingest.senders in the config file. Its token is the only one that may push here"},
		{Key: fStale, Label: "Expect a push every", Type: integrations.FieldDuration, Help: "Empty or 0 never complains. After this long without a push the instance shows as degraded"},
	}}
}

func (pushType) Validate(cfg integrations.Config) error {
	if s := cfg.String(fSender); s == "" || len(s) > 64 {
		return fmt.Errorf("config.%s: 1 to 64 characters", fSender)
	}
	return nil
}

func (pushType) Test(ctx context.Context, cfg integrations.Config, env integrations.Env) integrations.TestResult {
	return integrations.TestResult{OK: true,
		Summary: "Nothing to connect: this instance waits for POST /api/integrations/<id>/push from sender " + cfg.String(fSender) + "."}
}

func (pushType) New(cfg integrations.Config, env integrations.Env) (integrations.Instance, error) {
	return &instance{env: env, sender: cfg.String(fSender), stale: cfg.Duration(fStale, 0)}, nil
}

type instance struct {
	env    integrations.Env
	sender string
	stale  time.Duration

	mu    sync.Mutex
	last  time.Time
	start time.Time
	nodes map[string]integrations.ExtNode
}

func (i *instance) Sender() string { return i.sender }

func (i *instance) Run(ctx context.Context, sink integrations.Sink) error {
	i.mu.Lock()
	i.start = i.env.Clock.Now()
	i.mu.Unlock()
	<-ctx.Done()
	return ctx.Err()
}

func (i *instance) Discover(context.Context) (integrations.Inventory, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	inv := integrations.Inventory{}
	for _, n := range i.nodes {
		inv.Nodes = append(inv.Nodes, n)
	}
	return inv, nil
}

func (i *instance) Health() integrations.InstanceHealth {
	i.mu.Lock()
	defer i.mu.Unlock()
	h := integrations.InstanceHealth{Connected: true}
	if i.stale > 0 {
		since := i.last
		if since.IsZero() {
			since = i.start
		}
		if !since.IsZero() {
			if age := i.env.Clock.Now().Sub(since); age >= i.stale {
				h.Degraded, h.Detail = true, "no push for "+integrations.Ago(age)
			}
		}
	}
	return h
}

func (i *instance) Close(context.Context) error { return nil }

// Payload is the body of a push.
type Payload struct {
	V int `json:"v"`
	// Complete says the nodes are a full snapshot: objects of the scope
	// that are not listed are gone.
	Complete bool   `json:"complete"`
	Scope    string `json:"scope"`
	Nodes    []Node `json:"nodes"`
	Links    []Link `json:"links"`
	Items    []Item `json:"items"`
}

// Node declares an object that is a node.
type Node struct {
	Ext     string   `json:"ext"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Parent  string   `json:"parent"`
	Address string   `json:"address"`
	Tags    []string `json:"tags"`
	Doc     string   `json:"doc"`
	// NodeID asks for a node id; an existing node with it is bound.
	NodeID string `json:"node_id"`
	// Up reports availability, with the lowest rank (agent, probe first).
	Up *bool `json:"up"`
}

// Link draws a link between two objects, or from an object to a node id.
type Link struct {
	From   string `json:"from"`
	To     string `json:"to"`
	ToNode string `json:"to_node"`
	Type   string `json:"type"`
}

// Item is one value of an object.
type Item struct {
	Node  string          `json:"node"`
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
	Name  string          `json:"name"`
	Unit  string          `json:"unit"`
	At    string          `json:"at"`
}

func bad(format string, a ...any) error {
	return fmt.Errorf("%w: %s", integrations.ErrInvalid, fmt.Sprintf(format, a...))
}

// Parse reads and checks a payload without applying it. Errors name the
// entry that is wrong.
func Parse(body []byte, now time.Time) (Payload, []integrations.ExtValue, error) {
	var p Payload
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return p, nil, bad("body is not a push payload: %v", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return p, nil, bad("body has more than one JSON value")
	}
	if p.V != 1 {
		return p, nil, bad("v must be 1")
	}
	if len(p.Nodes) > MaxNodes || len(p.Links) > MaxLinks || len(p.Items) > MaxItems {
		return p, nil, bad("at most %d nodes, %d links and %d items per push", MaxNodes, MaxLinks, MaxItems)
	}
	if len(p.Nodes)+len(p.Links)+len(p.Items) == 0 && !p.Complete {
		return p, nil, bad("nothing to apply")
	}
	seen := map[string]bool{}
	for k, n := range p.Nodes {
		switch {
		case n.Ext == "" || len(n.Ext) > 256:
			return p, nil, bad("nodes[%d].ext: 1 to 256 characters", k)
		case seen[n.Ext]:
			return p, nil, bad("nodes[%d].ext: %q appears twice", k, n.Ext)
		case n.Kind != "" && !oneOf(n.Kind, topo.Kinds):
			return p, nil, bad("nodes[%d].kind: %q is not one of %v", k, n.Kind, topo.Kinds)
		case n.NodeID != "" && topo.ValidID(n.NodeID) != nil:
			return p, nil, bad("nodes[%d].node_id: %v", k, topo.ValidID(n.NodeID))
		}
		seen[n.Ext] = true
	}
	for k, l := range p.Links {
		switch {
		case l.From == "":
			return p, nil, bad("links[%d].from is required", k)
		case (l.To == "") == (l.ToNode == ""):
			return p, nil, bad("links[%d]: set exactly one of to (an ext id) and to_node (a node id)", k)
		case !oneOf(l.Type, topo.LinkTypes):
			return p, nil, bad("links[%d].type: %q is not one of %v", k, l.Type, topo.LinkTypes)
		}
	}
	vals := make([]integrations.ExtValue, 0, len(p.Items))
	for k, it := range p.Items {
		if it.Node == "" || it.Key == "" {
			return p, nil, bad("items[%d]: node and key are required", k)
		}
		v := integrations.ExtValue{Node: it.Node, Key: it.Key, Name: it.Name, Unit: it.Unit, At: now}
		raw := bytes.TrimSpace(it.Value)
		switch {
		case len(raw) == 0 || string(raw) == "null":
			return p, nil, bad("items[%d].value is required", k)
		case raw[0] == '"':
			var s string
			if err := json.Unmarshal(raw, &s); err != nil {
				return p, nil, bad("items[%d].value: %v", k, err)
			}
			v.Raw = s
		case string(raw) == "true" || string(raw) == "false":
			v.Raw, v.Kind = string(raw), "bool"
		default:
			f, err := strconv.ParseFloat(string(raw), 64)
			if err != nil {
				return p, nil, bad("items[%d].value must be a number, a string or a bool", k)
			}
			v.Raw, v.Kind = strconv.FormatFloat(f, 'f', -1, 64), "number"
		}
		if it.At != "" {
			t, err := time.Parse(time.RFC3339, it.At)
			if err != nil {
				return p, nil, bad("items[%d].at must be RFC 3339, for example 2026-12-07T10:00:00Z", k)
			}
			if t.After(now.Add(5 * time.Minute)) {
				return p, nil, bad("items[%d].at is more than 5 minutes in the future", k)
			}
			v.At = t
		}
		vals = append(vals, v)
	}
	return p, vals, nil
}

func oneOf(v string, set []string) bool {
	for _, s := range set {
		if s == v {
			return true
		}
	}
	return false
}

func (i *instance) Push(body []byte, sink integrations.Sink, now time.Time) (integrations.PushResult, error) {
	p, vals, err := Parse(body, now)
	if err != nil {
		return integrations.PushResult{}, err
	}
	if p.Complete {
		if rs, ok := sink.(integrations.RunStarter); ok {
			rs.NewRun()
		}
	}
	res := integrations.PushResult{Complete: p.Complete}
	i.mu.Lock()
	if i.nodes == nil || (p.Complete && p.Scope == "") {
		i.nodes = map[string]integrations.ExtNode{}
	}
	i.mu.Unlock()
	for _, n := range p.Nodes {
		en := integrations.ExtNode{Ext: n.Ext, Name: n.Name, Kind: n.Kind, Parent: n.Parent, Address: n.Address, Tags: n.Tags,
			Doc: n.Doc, NodeID: n.NodeID, Scope: p.Scope}
		if en.Name == "" {
			en.Name = n.Ext
		}
		sink.Node(en)
		i.mu.Lock()
		i.nodes[n.Ext] = en
		i.mu.Unlock()
		res.Nodes++
	}
	for _, n := range p.Nodes {
		if n.Up != nil {
			sink.Availability(n.Ext, *n.Up)
		}
	}
	for _, l := range p.Links {
		sink.Link(integrations.ExtLink{From: l.From, To: l.To, ToNode: l.ToNode, Type: l.Type})
		res.Refs = append(res.Refs, l.From)
		if l.To != "" {
			res.Refs = append(res.Refs, l.To)
		}
		res.Links++
	}
	for _, v := range vals {
		sink.Item(v)
		res.Refs = append(res.Refs, v.Node)
		res.Items++
	}
	if p.Complete {
		sink.Complete(p.Scope, now)
	}
	i.mu.Lock()
	i.last = now
	i.mu.Unlock()
	return res, nil
}
