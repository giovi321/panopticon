package dashboard

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// The description of the card types for a client that designs a dashboard
// without seeing the editor (the MCP tools). The web registry
// (web/src/dashboard/cards) stays the source of what a card draws; a test
// (docs_sync_test.go) keeps this description and the registry in step: the
// type names, the size limits and the settings keys.

// Setting describes one key of a card's settings object.
type Setting struct {
	Key         string `json:"key"`
	Type        string `json:"type"` // string, boolean, integer, number, string[], object[]
	Description string `json:"description"`
	// Enum lists the allowed values of a string, or of the items of a
	// string[].
	Enum []string `json:"enum,omitempty"`
	// Pattern is the regular expression a string must match, for a value
	// whose choices depend on the configuration.
	Pattern string `json:"pattern,omitempty"`
	Default any    `json:"default,omitempty"`
	// Min and Max bound a number, or the length of a list or a string.
	Min *float64 `json:"min,omitempty"`
	Max *float64 `json:"max,omitempty"`
	// Items describes the keys of each object of an object[] setting.
	Items []Setting `json:"items,omitempty"`
}

// sourcePattern is the shape of a history source name, as GET
// /api/history/series accepts it: auto, own, an integration id or a type name.
const sourcePattern = `^[a-z0-9][a-z0-9_-]{0,31}$`

// CardDoc describes one card type: what it draws, its size limits and its
// settings.
type CardDoc struct {
	Type        string    `json:"type"`
	Label       string    `json:"label"`
	Group       string    `json:"group"`
	Description string    `json:"description"`
	Initial     Size      `json:"initial"`
	MinW        int       `json:"minW"`
	MaxW        int       `json:"maxW"`
	MinH        int       `json:"minH"`
	MaxH        int       `json:"maxH"`
	Settings    []Setting `json:"settings"`
	// Example is a complete card of the type, ready to use.
	Example Card `json:"example"`
}

// Size is a width and height in grid units.
type Size struct {
	W int `json:"w"`
	H int `json:"h"`
}

func num(f float64) *float64 { return &f }

var titleSetting = Setting{Key: "title", Type: "string", Description: "Heading of the card; empty or missing shows the type's own heading", Max: num(MaxNameLen)}

func example(id, typ string, w, h int, settings string) Card {
	return Card{ID: id, Type: typ, X: 0, Y: 0, W: w, H: h, Settings: json.RawMessage(settings)}
}

// cardDocs is in the order of the card picker.
var cardDocs = []CardDoc{
	{
		Type: "issues", Label: "Issues", Group: "Issues", Description: "The open issues as a list, each with its stack light and the thinking orb while triage runs",
		Initial: Size{5, 8},
		Settings: []Setting{titleSetting,
			{Key: "limit", Type: "integer", Description: "How many issues to list; 0 lists all", Default: 0, Min: num(0), Max: num(50)}},
		Example: example("issues", "issues", 5, 8, `{"limit": 10}`),
	},
	{
		Type: "estate-light", Label: "Stack light", Group: "Issues", Description: "The stack light tower of the whole estate, or of one host",
		Initial: Size{3, 5},
		Settings: []Setting{titleSetting,
			{Key: "words", Type: "boolean", Description: "Write the state in words next to the tower", Default: true},
			{Key: "node", Type: "string", Description: "Id of a fleet host to show its own tower; empty is the whole estate", Default: ""}},
		Example: example("light", "estate-light", 3, 5, `{"words": true}`),
	},
	{
		Type: "hosts", Label: "Host table", Group: "Fleet", Description: "The fleet table: hosts with their state, CPU, memory, disk and temperature meters, containers and when they last reported",
		Initial: Size{7, 8},
		Settings: []Setting{titleSetting,
			{Key: "note", Type: "boolean", Description: "Show the note under the table (which values are marked, what Seen means)", Default: true},
			{Key: "sparks", Type: "string[]", Description: "The meters that carry a sparkline from the history", Enum: []string{"cpu", "mem", "disk"}, Default: []string{"cpu"}},
			{Key: "sparkRange", Type: "string", Description: "Span of the sparklines", Enum: []string{"1h", "24h"}, Default: "24h"}},
		Example: example("fleet", "hosts", 7, 8, `{"sparks": ["cpu", "mem"], "sparkRange": "24h"}`),
	},
	{
		Type: "containers", Label: "Container table", Group: "Fleet", Description: "Containers grouped by compose stack under their host",
		Initial: Size{7, 10},
		Settings: []Setting{titleSetting,
			{Key: "note", Type: "boolean", Description: "Show the note under the table", Default: true}},
		Example: example("containers", "containers", 7, 10, `{}`),
	},
	{
		Type: "disks", Label: "Disks", Group: "Fleet", Description: "One row per physical disk of every host, worst first: health score from 0 to 100 (below 60 warning, below 30 critical), temperature, power-on time, SSD wear, the latest self-test and what lowered the score",
		Initial: Size{7, 8},
		Settings: []Setting{titleSetting,
			{Key: "host", Type: "string", Description: "Id of a fleet host to list only its disks; empty lists the disks of every host", Default: ""},
			{Key: "holds", Type: "boolean", Description: "Show what each disk holds (its array, pool or mount point), from the storage layout", Default: true},
			{Key: "note", Type: "boolean", Description: "Show the note under the table (how the score is built)", Default: true}},
		Example: example("disks", "disks", 7, 8, `{}`),
	},
	{
		Type: "storage", Label: "Storage", Group: "Fleet", Description: "One host's disk layout as stacks (arrays, pools, volume groups, lone disks) with health scores, states, usage and mount points; without a host, one summary row per machine, troubled first",
		Initial: Size{7, 8},
		Settings: []Setting{titleSetting,
			{Key: "host", Type: "string", Description: "Id of a host to show its layout; empty shows the estate summary", Default: ""}},
		Example: example("storage", "storage", 7, 8, `{}`),
	},
	{
		Type: "minimap", Label: "Map", Group: "Fleet", Description: "A cropped, live, read-only view of the map with compose stacks folded; a click opens the full map at that node",
		Initial: Size{4, 5},
		Settings: []Setting{titleSetting,
			{Key: "root", Type: "string", Description: "Id of a map node: the card shows it and everything that runs on it, is powered by it or reaches the network through it; empty is the whole estate", Default: ""},
			{Key: "hl", Type: "string", Description: "Highlight in the map's hash form: comma-separated terms from hosts, vms, containers, stacks, issues, down, stale, maint, unbound, tag:<tag>, q:<text>, any, chain", Default: "", Max: num(400)}},
		Example: example("map", "minimap", 4, 5, `{"hl": "issues"}`),
	},
	{
		Type: "gauge", Label: "Gauges", Group: "Figures", Description: "Values of any nodes on dials, as many as the card's size fits, each against its warning and critical levels",
		Initial: Size{5, 3},
		Settings: []Setting{titleSetting,
			{Key: "node", Type: "string", Description: "Id of the node for gauges that name none (older layouts); new layouts set node on each gauge"},
			{Key: "gauges", Type: "object[]", Description: "The dials, in order; one per node and item key. The card draws as many as fit (about 120 px each) and says how many are not shown. Empty or missing fields follow the item (name, unit) and the enabled threshold rules that select it",
				Items: []Setting{
					{Key: "node", Type: "string", Description: "Id of the node the item belongs to"},
					{Key: "key", Type: "string", Description: "Item key of the node, for example cpu_usage or fs_usage/root (see list_dashboard_sources)"},
					{Key: "label", Type: "string", Description: "Text under the dial", Max: num(40)},
					{Key: "unit", Type: "string", Description: "Unit text; overrides the item's unit", Max: num(12)},
					{Key: "min", Type: "number", Description: "Start of the dial; default 0"},
					{Key: "max", Type: "number", Description: "End of the dial; default 100 for a percentage, else a round number above the value and levels"},
					{Key: "warn", Type: "number", Description: "Warning level; default the lowest warning raise level of the rules that select the item"},
					{Key: "crit", Type: "number", Description: "Critical level; default the lowest critical raise level of the rules"},
				}}},
		Example: example("host-gauges", "gauge", 5, 3, `{"gauges": [{"node": "orion", "key": "cpu_usage", "label": "CPU"}, {"node": "kestrel", "key": "memory_used", "label": "Memory"}]}`),
	},
	{
		Type: "stat", Label: "Stat tile", Group: "Figures", Description: "One figure with a line of context",
		Initial: Size{3, 2},
		Settings: []Setting{titleSetting,
			{Key: "metric", Type: "string", Description: "The figure shown", Default: "issues.open",
				Enum: []string{"issues.open", "issues.critical", "hosts.total", "hosts.down", "hosts.stale", "hosts.oldest", "rules.enabled"}},
			{Key: "hideZero", Type: "boolean", Description: "For issues.open, issues.critical, hosts.down and hosts.stale: a value of 0 shows small and grey, and the line under a figure leaves out zero parts (\"3 warning\", not \"0 critical, 3 warning\")", Default: true}},
		Example: example("down", "stat", 3, 2, `{"metric": "hosts.down"}`),
	},
	{
		Type: "figures", Label: "Figures strip", Group: "Figures", Description: "A compact strip of the figures that are not zero (open issues, critical issues, hosts down, hosts stale), and one quiet line when all of them are zero",
		Initial: Size{6, 1},
		Settings: []Setting{titleSetting,
			{Key: "metrics", Type: "string[]", Description: "The figures that can appear in the strip; each shows only while it is not zero", Enum: []string{"issues.open", "issues.critical", "hosts.down", "hosts.stale"}, Default: []string{"issues.open", "issues.critical", "hosts.down", "hosts.stale"}}},
		Example: example("figures", "figures", 6, 1, `{}`),
	},
	{
		Type: "timeseries", Label: "Time series", Group: "Figures", Description: "One item of up to six nodes over a time range as a line chart, with the rule's warning level as a dashed line",
		Initial: Size{6, 5},
		Settings: []Setting{titleSetting,
			{Key: "key", Type: "string", Description: "Item key drawn for every node, for example cpu_usage"},
			{Key: "nodes", Type: "string[]", Description: "Ids of the nodes to draw, at most 6", Max: num(6)},
			{Key: "ink", Type: "string", Description: "The node drawn in ink, the rest in grey; must be one of nodes; default the first"},
			{Key: "range", Type: "string", Description: "Time range", Enum: []string{"1h", "6h", "24h", "7d"}, Default: "24h"},
			{Key: "source", Type: "string", Description: "History source: auto asks the configured sources in order; else own, the id of an integration that serves history, or a type name listed in history.sources (home_assistant, openobserve)", Pattern: sourcePattern, Default: "auto"},
			{Key: "limit", Type: "boolean", Description: "Draw the warning level of the rules that select the item as a dashed line while it lies inside the value axis; a level outside it is written as \"limit 90 above\" and does not stretch the axis", Default: true},
			{Key: "yMin", Type: "number", Description: "Lowest value of the value axis; missing scales to the data (0 stays the baseline unless that would squash the data). Ignored when yMax is not above it"},
			{Key: "yMax", Type: "number", Description: "Highest value of the value axis; missing scales to the data with a little headroom"}},
		Example: example("cpu-history", "timeseries", 6, 5, `{"key": "cpu_usage", "nodes": ["orion", "kestrel"], "range": "24h"}`),
	},
}

// Docs returns the description of every card type, with the size limits
// taken from CardTypes so the two cannot differ.
func Docs() []CardDoc {
	out := make([]CardDoc, 0, len(cardDocs))
	for _, d := range cardDocs {
		spec := CardTypes[d.Type]
		d.MinW, d.MaxW, d.MinH, d.MaxH = spec.MinW, Columns, spec.MinH, spec.MaxH
		if d.Settings == nil {
			d.Settings = []Setting{}
		}
		out = append(out, d)
	}
	return out
}

// DocOf returns the description of one card type.
func DocOf(typ string) (CardDoc, bool) {
	for _, d := range Docs() {
		if d.Type == typ {
			return d, true
		}
	}
	return CardDoc{}, false
}

// Warnings lists what is probably wrong with the cards' settings although
// the server accepts it: a key the type does not know, a value of the wrong
// type or outside the allowed values. The web editor ignores such settings
// rather than failing, so they are warnings and not errors.
func Warnings(l Layout) []string {
	var out []string
	for _, c := range l.Cards {
		d, ok := DocOf(c.Type)
		if !ok {
			continue
		}
		var obj map[string]any
		if json.Unmarshal(c.Settings, &obj) != nil {
			continue
		}
		out = append(out, checkSettings(fmt.Sprintf("card %s settings", c.ID), d.Settings, obj)...)
	}
	return out
}

func checkSettings(where string, schema []Setting, obj map[string]any) []string {
	var out []string
	known := map[string]Setting{}
	for _, s := range schema {
		known[s.Key] = s
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		s, ok := known[k]
		if !ok {
			names := make([]string, 0, len(schema))
			for _, x := range schema {
				names = append(names, x.Key)
			}
			out = append(out, fmt.Sprintf("%s: %q is not a setting of this type and is ignored; the settings are %s", where, k, strings.Join(names, ", ")))
			continue
		}
		out = append(out, checkValue(where+"."+k, s, obj[k])...)
	}
	return out
}

func checkValue(where string, s Setting, v any) []string {
	if v == nil {
		return nil
	}
	bad := func(want string) []string {
		return []string{fmt.Sprintf("%s: expected %s, got %s; the value is ignored", where, want, jsonKind(v))}
	}
	switch s.Type {
	case "string":
		str, ok := v.(string)
		if !ok {
			return bad("a string")
		}
		if len(s.Enum) > 0 && !contains(s.Enum, str) {
			return []string{fmt.Sprintf("%s: %q is not one of %s; the default is used", where, str, strings.Join(s.Enum, ", "))}
		}
		if s.Pattern != "" && !regexp.MustCompile(s.Pattern).MatchString(str) {
			return []string{fmt.Sprintf("%s: %q does not match %s", where, str, s.Pattern)}
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return bad("true or false")
		}
	case "integer", "number":
		f, ok := v.(float64)
		if !ok {
			return bad("a number")
		}
		if s.Type == "integer" && f != float64(int64(f)) {
			return bad("a whole number")
		}
		if s.Min != nil && f < *s.Min || s.Max != nil && s.Type == "integer" && f > *s.Max {
			return []string{fmt.Sprintf("%s: %v is outside the limits and is clamped", where, f)}
		}
	case "string[]":
		list, ok := v.([]any)
		if !ok {
			return bad("a list of strings")
		}
		var out []string
		for _, e := range list {
			str, ok := e.(string)
			if !ok {
				return bad("a list of strings")
			}
			if len(s.Enum) > 0 && !contains(s.Enum, str) {
				out = append(out, fmt.Sprintf("%s: %q is not one of %s", where, str, strings.Join(s.Enum, ", ")))
			}
		}
		if s.Max != nil && float64(len(list)) > *s.Max {
			out = append(out, fmt.Sprintf("%s: %d entries; only the first %d are used", where, len(list), int(*s.Max)))
		}
		return out
	case "object[]":
		list, ok := v.([]any)
		if !ok {
			return bad("a list of objects")
		}
		var out []string
		if s.Max != nil && float64(len(list)) > *s.Max {
			out = append(out, fmt.Sprintf("%s: %d entries; only the first %d are used", where, len(list), int(*s.Max)))
		}
		for i, e := range list {
			o, ok := e.(map[string]any)
			if !ok {
				out = append(out, fmt.Sprintf("%s[%d]: expected an object", where, i))
				continue
			}
			out = append(out, checkSettings(fmt.Sprintf("%s[%d]", where, i), s.Items, o)...)
		}
		return out
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func jsonKind(v any) string {
	switch v.(type) {
	case string:
		return "a string"
	case bool:
		return "a boolean"
	case float64:
		return "a number"
	case []any:
		return "a list"
	case map[string]any:
		return "an object"
	}
	return "something else"
}
