// Package declarative holds the two integration types that need no code: rest
// polls a JSON API, mqtt_json listens to JSON messages on the MQTT broker.
// Both map a JSON document to nodes, items, links and availability with the
// same block: gjson paths select values, Go text/template builds ids and
// names.
package declarative

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/tidwall/gjson"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/topo"
)

// Mapping is the nodes block of an instance.
type Mapping struct {
	Nodes []NodeSpec
}

// NodeSpec declares the nodes one part of the document produces.
type NodeSpec struct {
	// ForEach is a gjson path to an array or an object whose members each
	// make a node; empty uses the whole document once.
	ForEach string   `json:"for_each"`
	Ext     string   `json:"ext"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Parent  string   `json:"parent"`
	NodeID  string   `json:"node_id"`
	Address string   `json:"address"`
	Doc     string   `json:"doc"`
	Tags    []string `json:"tags"`
	// Up is a gjson path (or template) whose value says the node is up.
	// UpMap turns text values into up (true) or down (false).
	Up    string          `json:"up"`
	UpMap map[string]bool `json:"up_map"`
	Items []ItemSpec      `json:"items"`
	Links []LinkSpec      `json:"links"`
}

// ItemSpec declares one item of a node.
type ItemSpec struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Unit string `json:"unit"`
	// Kind is number, bool or text; empty takes the JSON type.
	Kind string `json:"kind"`
	// Value is a gjson path, or a template when it contains {{.
	Value string `json:"value"`
	// Map turns the value, compared as text, into a bool, a number or
	// text. A value with no entry is reported and skipped.
	Map map[string]any `json:"map"`
	// Scale multiplies a number: 100 turns a share of 0.42 into 42.
	Scale *float64 `json:"scale"`
	// Message is a template rendered into the value's "message" attribute,
	// cut to 1000 characters. Empty text sets no attribute.
	Message string `json:"message"`
}

// LinkSpec draws a link from the node to another object of the instance, or
// to a node id.
type LinkSpec struct {
	To   string `json:"to"`
	Type string `json:"type"`
}

type compiled struct {
	spec  NodeSpec
	ext   *template.Template
	name  *template.Template
	pnt   *template.Template
	nid   *template.Template
	addr  *template.Template
	doc   *template.Template
	up    *template.Template
	items []compiledItem
	links []compiledLink
	tags  []*template.Template
}

type compiledItem struct {
	spec  ItemSpec
	key   *template.Template
	name  *template.Template
	value *template.Template // set when Value is a template
	msg   *template.Template // set when Message is not empty
}

type compiledLink struct {
	spec LinkSpec
	to   *template.Template
}

// Compiled is a mapping ready to run.
type Compiled struct {
	nodes []compiled
	// Quiet leaves a for_each that matches nothing unreported: an MQTT
	// filter such as zigbee2mqtt/+ also gets messages of other shapes.
	Quiet bool
}

var funcs = template.FuncMap{
	"slug":    integrations.Slug,
	"lower":   strings.ToLower,
	"upper":   strings.ToUpper,
	"trim":    strings.TrimSpace,
	"replace": func(old, new, s string) string { return strings.ReplaceAll(s, old, new) },
	"default": func(def, v any) any {
		if v == nil || v == "" {
			return def
		}
		return v
	},
}

func tmpl(name, text string) (*template.Template, error) {
	if text == "" {
		return nil, nil
	}
	return template.New(name).Funcs(funcs).Option("missingkey=error").Parse(text)
}

// ParseMapping reads the nodes field of a config: a list of node blocks.
// It checks everything that needs no document: field names, kinds, link
// types and that every template parses.
func ParseMapping(v any) (*Compiled, error) {
	if v == nil {
		return nil, errors.New("config.nodes: at least one node block")
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("config.nodes: %v", err)
	}
	var specs []NodeSpec
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&specs); err != nil {
		return nil, fmt.Errorf("config.nodes: %v", err)
	}
	if len(specs) == 0 {
		return nil, errors.New("config.nodes: at least one node block")
	}
	c := &Compiled{}
	for k, s := range specs {
		where := fmt.Sprintf("config.nodes[%d]", k)
		cn, err := compileNode(s)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", where, err)
		}
		c.nodes = append(c.nodes, cn)
	}
	return c, nil
}

func compileNode(s NodeSpec) (cn compiled, err error) {
	cn.spec = s
	if s.Ext == "" {
		return cn, errors.New("ext is required: a template such as \"pool-{{ .name }}\"")
	}
	if s.Kind != "" && !contains(topo.Kinds, s.Kind) {
		return cn, fmt.Errorf("kind %q is not one of %s", s.Kind, strings.Join(topo.Kinds, ", "))
	}
	for name, p := range map[string]**template.Template{"ext": &cn.ext, "name": &cn.name, "parent": &cn.pnt,
		"node_id": &cn.nid, "address": &cn.addr, "doc": &cn.doc} {
		text := map[string]string{"ext": s.Ext, "name": s.Name, "parent": s.Parent, "node_id": s.NodeID, "address": s.Address, "doc": s.Doc}[name]
		if *p, err = tmpl(name, text); err != nil {
			return cn, fmt.Errorf("%s: %v", name, err)
		}
	}
	for _, t := range s.Tags {
		tt, err := tmpl("tag", t)
		if err != nil {
			return cn, fmt.Errorf("tags: %v", err)
		}
		cn.tags = append(cn.tags, tt)
	}
	if strings.Contains(s.Up, "{{") {
		if cn.up, err = tmpl("up", s.Up); err != nil {
			return cn, fmt.Errorf("up: %v", err)
		}
	}
	seen := map[string]bool{}
	for j, it := range s.Items {
		w := fmt.Sprintf("items[%d]", j)
		if it.Key == "" || it.Value == "" {
			return cn, fmt.Errorf("%s: key and value are required", w)
		}
		if it.Kind != "" && !contains([]string{"number", "bool", "text"}, it.Kind) {
			return cn, fmt.Errorf("%s.kind: number, bool or text", w)
		}
		ci := compiledItem{spec: it}
		if ci.key, err = tmpl("key", it.Key); err != nil {
			return cn, fmt.Errorf("%s.key: %v", w, err)
		}
		if ci.name, err = tmpl("name", it.Name); err != nil {
			return cn, fmt.Errorf("%s.name: %v", w, err)
		}
		if strings.Contains(it.Value, "{{") {
			if ci.value, err = tmpl("value", it.Value); err != nil {
				return cn, fmt.Errorf("%s.value: %v", w, err)
			}
		}
		if it.Message != "" {
			if ci.msg, err = tmpl("message", it.Message); err != nil {
				return cn, fmt.Errorf("%s.message: %v", w, err)
			}
		}
		if !strings.Contains(it.Key, "{{") {
			if seen[it.Key] {
				return cn, fmt.Errorf("%s.key: %q appears twice", w, it.Key)
			}
			seen[it.Key] = true
		}
		cn.items = append(cn.items, ci)
	}
	for j, l := range s.Links {
		w := fmt.Sprintf("links[%d]", j)
		if l.To == "" || !contains(topo.LinkTypes, l.Type) {
			return cn, fmt.Errorf("%s: to and a type of %s are required", w, strings.Join(topo.LinkTypes, ", "))
		}
		to, err := tmpl("to", l.To)
		if err != nil {
			return cn, fmt.Errorf("%s.to: %v", w, err)
		}
		cn.links = append(cn.links, compiledLink{spec: l, to: to})
	}
	return cn, nil
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// Result is what a mapping makes of one document.
type Result struct {
	Nodes  []integrations.ExtNode
	Links  []integrations.ExtLink
	Values []integrations.ExtValue
	// Up maps an ext id to its availability.
	Up map[string]bool
	// Problems are things that did not map (a template with a missing
	// field, a value with no map entry), each once. A run with problems is
	// not a complete snapshot.
	Problems []string
	// Unmapped lists map misses as "<item key>=<value>", each once.
	Unmapped []string
}

func (r *Result) problem(format string, a ...any) {
	text := fmt.Sprintf(format, a...)
	for _, p := range r.Problems {
		if p == text {
			return
		}
	}
	if len(r.Problems) < 20 {
		r.Problems = append(r.Problems, text)
	}
}

// Apply maps a JSON document. extra is added to every template's data (the
// topic of an MQTT message). now stamps the values.
func (c *Compiled) Apply(doc []byte, extra map[string]any, now time.Time) Result {
	res := Result{Up: map[string]bool{}}
	if !gjson.ValidBytes(doc) {
		res.problem("the document is not valid JSON")
		return res
	}
	root := gjson.ParseBytes(doc)
	type parentRef struct {
		ext    string
		parent string
		links  []integrations.ExtLink
	}
	var pending []parentRef
	exts := map[string]bool{}
	for bi := range c.nodes {
		cn := &c.nodes[bi]
		for _, el := range elements(root, cn.spec.ForEach, &res, c.Quiet) {
			data := el.data(extra)
			ext, ok := res.render(cn.ext, data, "ext")
			if !ok || ext == "" {
				continue
			}
			if exts[ext] {
				res.problem("ext %q is declared twice; the second is ignored", ext)
				continue
			}
			exts[ext] = true
			n := integrations.ExtNode{Ext: ext, Kind: cn.spec.Kind}
			n.Name, _ = res.render(cn.name, data, "name")
			if n.Name == "" {
				n.Name = ext
			}
			n.Address, _ = res.render(cn.addr, data, "address")
			n.Doc, _ = res.render(cn.doc, data, "doc")
			n.NodeID, _ = res.render(cn.nid, data, "node_id")
			if n.NodeID != "" && topo.ValidID(n.NodeID) != nil {
				res.problem("node_id %q: %v", n.NodeID, topo.ValidID(n.NodeID))
				n.NodeID = ""
			}
			for _, t := range cn.tags {
				if s, ok := res.render(t, data, "tag"); ok && s != "" {
					n.Tags = append(n.Tags, s)
				}
			}
			parent, _ := res.render(cn.pnt, data, "parent")
			res.Nodes = append(res.Nodes, n)
			pr := parentRef{ext: ext, parent: parent}
			for _, l := range cn.links {
				if to, ok := res.render(l.to, data, "link"); ok && to != "" {
					pr.links = append(pr.links, integrations.ExtLink{From: ext, To: to, Type: l.spec.Type})
				}
			}
			pending = append(pending, pr)
			if cn.spec.Up != "" {
				if up, ok := el.up(cn, data, &res); ok {
					res.Up[ext] = up
				}
			}
			for ii := range cn.items {
				c.item(&res, cn, &cn.items[ii], el, data, ext, now)
			}
		}
	}
	// A parent or link target that is another object of this instance is an
	// ext id; anything else is a node id.
	for k := range res.Nodes {
		pr := pending[k]
		if pr.parent != "" {
			if exts[pr.parent] {
				res.Nodes[k].Parent = pr.parent
			} else {
				res.Links = append(res.Links, integrations.ExtLink{From: pr.ext, ToNode: pr.parent, Type: topo.RunsOn})
			}
		}
		for _, l := range pr.links {
			if !exts[l.To] {
				l.ToNode, l.To = l.To, ""
			}
			res.Links = append(res.Links, l)
		}
	}
	return res
}

func (r *Result) render(t *template.Template, data map[string]any, what string) (string, bool) {
	if t == nil {
		return "", true
	}
	var b bytes.Buffer
	if err := t.Execute(&b, data); err != nil {
		r.problem("%s: %v", what, trimExecErr(err))
		return "", false
	}
	return strings.TrimSpace(b.String()), true
}

func trimExecErr(err error) string {
	s := err.Error()
	if i := strings.Index(s, ": "); i >= 0 && strings.HasPrefix(s, "template: ") {
		s = s[i+2:]
	}
	return s
}

// element is one object a node block applies to.
type element struct {
	res   gjson.Result
	key   string
	index int
}

func elements(root gjson.Result, path string, res *Result, quiet bool) []element {
	if path == "" {
		return []element{{res: root}}
	}
	got := root.Get(path)
	if !got.Exists() {
		if !quiet {
			res.problem("for_each %q matches nothing in the document", path)
		}
		return nil
	}
	var out []element
	switch {
	case got.IsArray():
		i := 0
		got.ForEach(func(_, v gjson.Result) bool {
			out = append(out, element{res: v, index: i})
			i++
			return true
		})
	case got.IsObject():
		i := 0
		got.ForEach(func(k, v gjson.Result) bool {
			out = append(out, element{res: v, key: k.String(), index: i})
			i++
			return true
		})
	default:
		res.problem("for_each %q is not an array or an object", path)
	}
	return out
}

// data is the template data: the fields of an object element at the top
// level, plus key (the member name of an object), index, value (a scalar
// element) and what the caller adds.
func (e element) data(extra map[string]any) map[string]any {
	d := map[string]any{}
	dec := json.NewDecoder(strings.NewReader(e.res.Raw))
	dec.UseNumber() // numbers print as the source wrote them, not as 1e+06
	var v any
	if err := dec.Decode(&v); err != nil {
		v = e.res.Value()
	}
	if m, ok := v.(map[string]any); ok {
		for k, x := range m {
			d[k] = x
		}
	} else {
		d["value"] = v
	}
	if _, ok := d["key"]; !ok {
		d["key"] = e.key
	}
	if _, ok := d["index"]; !ok {
		d["index"] = e.index
	}
	for k, x := range extra {
		d[k] = x
	}
	return d
}

var upWords = map[string]bool{"up": true, "online": true, "running": true, "ok": true, "true": true, "yes": true, "on": true, "1": true,
	"healthy": true, "available": true, "active": true}

func (e element) up(cn *compiled, data map[string]any, res *Result) (bool, bool) {
	var v gjson.Result
	if cn.up != nil {
		s, ok := res.render(cn.up, data, "up")
		if !ok {
			return false, false
		}
		v = gjson.Parse(strconv.Quote(s))
	} else {
		v = e.res.Get(cn.spec.Up)
	}
	if !v.Exists() || v.Type == gjson.Null {
		return false, false
	}
	if m, ok := cn.spec.UpMap[v.String()]; ok {
		return m, true
	}
	switch v.Type {
	case gjson.True:
		return true, true
	case gjson.False:
		return false, true
	case gjson.Number:
		return v.Num != 0, true
	}
	w := strings.ToLower(strings.TrimSpace(v.String()))
	if len(cn.spec.UpMap) > 0 {
		res.problem("up value %q has no entry in up_map", v.String())
		return false, false
	}
	return upWords[w], true
}

func (c *Compiled) item(res *Result, cn *compiled, ci *compiledItem, el element, data map[string]any, ext string, now time.Time) {
	key, ok := res.render(ci.key, data, "item key")
	if !ok || key == "" {
		return
	}
	name, _ := res.render(ci.name, data, "item name")
	v := integrations.ExtValue{Node: ext, Key: key, Name: name, Unit: ci.spec.Unit, Kind: ci.spec.Kind, At: now}
	var got gjson.Result
	if ci.value != nil {
		s, ok := res.render(ci.value, data, "value of "+key)
		if !ok {
			return
		}
		got = gjson.Parse(strconv.Quote(s))
		if f, err := strconv.ParseFloat(s, 64); err == nil && s != "" {
			got = gjson.Parse(strconv.FormatFloat(f, 'f', -1, 64))
		}
	} else {
		got = el.res.Get(ci.spec.Value)
	}
	if !got.Exists() || got.Type == gjson.Null {
		// The source does not have it now: the item goes stale.
		return
	}
	if got.IsObject() || got.IsArray() {
		res.problem("value %q of %s is an object or a list, not a value", ci.spec.Value, key)
		return
	}
	if len(ci.spec.Map) > 0 {
		m, ok := ci.spec.Map[got.String()]
		if !ok {
			res.problem("value %q of %s has no entry in map", got.String(), key)
			if u := key + "=" + got.String(); len(res.Unmapped) < 20 && !contains(res.Unmapped, u) {
				res.Unmapped = append(res.Unmapped, u)
			}
			return
		}
		switch x := m.(type) {
		case bool:
			v.Raw, v.Kind = strconv.FormatBool(x), "bool"
		case float64:
			v.Raw, v.Kind = strconv.FormatFloat(x, 'f', -1, 64), "number"
		case string:
			v.Raw, v.Kind = x, ""
		default:
			res.problem("map of %s: entries are a bool, a number or text", key)
			return
		}
		if ci.spec.Kind != "" {
			v.Kind = ci.spec.Kind
		}
		res.appendValue(v, ci, data)
		return
	}
	switch got.Type {
	case gjson.True, gjson.False:
		v.Raw = strconv.FormatBool(got.Bool())
		if v.Kind == "" {
			v.Kind = "bool"
		}
	case gjson.Number:
		f := got.Num
		if ci.spec.Scale != nil {
			f *= *ci.spec.Scale
			v.Raw = strconv.FormatFloat(round(f), 'f', -1, 64)
		} else {
			v.Raw = got.Raw
		}
		if v.Kind == "" {
			v.Kind = "number"
		}
	default:
		v.Raw = got.String()
		if ci.spec.Scale != nil && v.Kind == "number" {
			if f, err := strconv.ParseFloat(v.Raw, 64); err == nil {
				v.Raw = strconv.FormatFloat(round(f**ci.spec.Scale), 'f', -1, 64)
			}
		}
	}
	if v.Kind == "bool" {
		switch strings.ToLower(v.Raw) {
		case "true", "1", "on", "yes":
			v.Raw = "true"
		case "false", "0", "off", "no":
			v.Raw = "false"
		default:
			res.problem("value %q of %s is not a bool", v.Raw, key)
			return
		}
	}
	if v.Kind == "number" {
		if _, err := strconv.ParseFloat(v.Raw, 64); err != nil {
			res.problem("value %q of %s is not a number", v.Raw, key)
			return
		}
	}
	res.appendValue(v, ci, data)
}

// maxMessage is the longest item message, in characters.
const maxMessage = 1000

// appendValue adds v, with the rendered message as its attributes.
func (r *Result) appendValue(v integrations.ExtValue, ci *compiledItem, data map[string]any) {
	if ci.msg != nil {
		// The message is decoration: one that cannot render (a field the
		// post lacks) is not a problem. The value then carries an empty
		// attribute object, which clears the message of an earlier post.
		v.Attributes = []byte("{}")
		var b bytes.Buffer
		if ci.msg.Execute(&b, data) == nil {
			text := strings.TrimSpace(b.String())
			if rs := []rune(text); len(rs) > maxMessage {
				text = string(rs[:maxMessage])
			}
			if text != "" {
				v.Attributes, _ = json.Marshal(map[string]string{"message": text})
			}
		}
	}
	r.Values = append(r.Values, v)
}

func round(f float64) float64 {
	const p = 1e6
	if f >= 0 {
		return float64(int64(f*p+0.5)) / p
	}
	return -float64(int64(-f*p+0.5)) / p
}

// Emit sends a result through the sink. complete adds a Complete of the
// default scope, and only when nothing went wrong.
func (r Result) Emit(sink integrations.Sink, complete bool, now time.Time) {
	for _, n := range r.Nodes {
		sink.Node(n)
	}
	for _, l := range r.Links {
		sink.Link(l)
	}
	for _, v := range r.Values {
		sink.Item(v)
	}
	ups := make([]string, 0, len(r.Up))
	for e := range r.Up {
		ups = append(ups, e)
	}
	sort.Strings(ups)
	for _, e := range ups {
		sink.Availability(e, r.Up[e])
	}
	if complete && len(r.Problems) == 0 {
		sink.Complete("", now)
	}
}
