package mcpwrite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/dashboard"
	"github.com/giovi321/panopticon/internal/docker"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/triage"
)

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

func intProp(desc string, lo, hi int) map[string]any {
	return map[string]any{"type": "integer", "description": desc, "minimum": lo, "maximum": hi}
}

var (
	xProp    = intProp("Column of the card's left edge, 0 to 11", 0, dashboard.Columns-1)
	yProp    = intProp("Row of the card's top edge, 0 or more; a row is 56 px", 0, dashboard.MaxRows-1)
	wProp    = intProp("Width in columns, 1 to 12; at least the type's minW", 1, dashboard.Columns)
	hProp    = intProp("Height in rows; within the type's minH and maxH", 1, 40)
	pageProp = str("Dashboard page id, see list_dashboards; left out is the first page")
	idEx     = "Card id: 1 to 40 lowercase letters, digits or dashes"
)

const layoutDesc = "The layout: {\"version\": 1, \"cards\": [{\"id\", \"type\", \"x\", \"y\", \"w\", \"h\", \"settings\": {}, \"css\": \"\"}], \"css\": \"\"}. " +
	"The order of cards is the phone order. Cards sit on a 12-column grid and may not overlap. Settings per type: list_card_types"

func (t *Toolset) meta(ctx context.Context, note string) dashboard.Meta {
	return dashboard.Meta{Actor: actor.From(ctx), Source: store.SourceMCP, Note: note}
}

func (t *Toolset) dashboardTools() []triage.Tool {
	if t.Dashboards == nil {
		return nil
	}
	return []triage.Tool{
		{
			Name: "get_dashboard",
			Description: "The dashboard page now: its name, whether it is still the default layout, the full layout (cards with type, grid place, settings and CSS, and the dashboard CSS), whether advanced mode " +
				"is on (card and dashboard CSS are applied only then; the server stores it either way), and the number of the newest layout version.",
			Properties: map[string]any{"dashboard": pageProp},
			Run:        t.getDashboard,
		},
		{
			Name: "list_card_types",
			Description: "Everything needed to design a dashboard: the grid (12 columns, rows of 56 px, limits), and every card type with what it draws, its default and limit sizes, its settings (key, type, allowed values, default) " +
				"and a ready example card. Also the CSS rules for card and dashboard CSS. Heights: hosts, issues, containers and figures are as high as their content when viewed (h only reserves room while editing); every other card is at least h rows high.",
			Run: t.listCardTypes,
		},
		{
			Name: "list_dashboard_sources",
			Description: "What a card can show, compactly. kind hosts: fleet hosts (id, name, state). containers: container and stack nodes. integrations: nodes reported by integration instances. " +
				"items: with node, that node's item keys with name, unit, kind and last value (the key goes in gauge and timeseries settings); without node, the item keys across all nodes with their unit and how many nodes have them.",
			Properties: map[string]any{
				"kind":  map[string]any{"type": "string", "enum": []string{"hosts", "containers", "integrations", "items"}, "description": "What to list; default hosts"},
				"node":  str("Node id, for kind items"),
				"query": str("Only entries whose id, name or key contains this text, ignoring case"),
				"limit": intProp("Most entries, default 100", 1, 500),
			},
			Run: t.listSources,
		},
		{
			Name:        "validate_dashboard_layout",
			Description: "Dry run: check a layout with the checks the server applies on save (grid, sizes, card types, overlaps, settings size, CSS limits) and say what looks wrong in the settings (unknown keys, values outside the allowed ones). Stores nothing.",
			Properties:  map[string]any{"layout": map[string]any{"type": "object", "description": layoutDesc}},
			Required:    []string{"layout"},
			Run:         t.validateLayout,
		},
		{
			Name: "apply_dashboard_layout", Write: true, Idempotent: true,
			Description: "Replace the whole layout of the dashboard page. It is checked like validate_dashboard_layout and refused with the reason when it fails. Every apply is stored as a numbered version, so list_dashboard_versions and rollback_dashboard can undo it. " +
				"Card and dashboard CSS is stored but applied only while advanced mode is on in Settings > Dashboard (the owner's switch; this tool cannot change it).",
			Properties: map[string]any{
				"dashboard": pageProp,
				"layout":    map[string]any{"type": "object", "description": layoutDesc},
				"name":      str("New dashboard name, 1 to 60 characters; left out keeps it"),
			},
			Required: []string{"layout"},
			Run:      t.applyLayout,
		},
		{
			Name: "add_dashboard_card", Write: true,
			Description: "Add one card to the dashboard page, at the end of the phone order. Without x and y it takes the first free place; without w and h the type's default size. Stored as a new layout version.",
			Properties: map[string]any{
				"dashboard": pageProp,
				"type":      str("Card type, see list_card_types"),
				"id":        str(idEx + "; left out takes the type name"),
				"x":         xProp, "y": yProp, "w": wProp, "h": hProp,
				"settings": map[string]any{"type": "object", "description": "Settings of the type, see list_card_types"},
				"css":      str("CSS for this card only, at most 4 KiB; :scope is the card"),
			},
			Required: []string{"type"},
			Run:      t.addCard,
		},
		{
			Name: "move_dashboard_card", Write: true, Idempotent: true,
			Description: "Move or resize one card: give any of x, y, w and h. Refused when the result overlaps another card or breaks the size limits (nothing is pushed aside). Stored as a new layout version.",
			Properties:  map[string]any{"dashboard": pageProp, "id": str(idEx), "x": xProp, "y": yProp, "w": wProp, "h": hProp},
			Required:    []string{"id"},
			Run:         t.moveCard,
		},
		{
			Name: "update_dashboard_card", Write: true, Idempotent: true,
			Description: "Change one card's settings and CSS. settings replaces the card's whole settings object (read it with get_dashboard first to change one key); css replaces its CSS, and an empty string clears it. " +
				"Stored as a new layout version.",
			Properties: map[string]any{
				"dashboard": pageProp,
				"id":        str(idEx),
				"settings":  map[string]any{"type": "object", "description": "The card's new settings"},
				"css":       str("The card's new CSS, at most 4 KiB"),
			},
			Required: []string{"id"},
			Run:      t.updateCard,
		},
		{
			Name: "remove_dashboard_card", Write: true, Destructive: true,
			Description: "Destructive: remove one card with its settings and CSS from the dashboard page. The previous layout stays in the version history, so rollback_dashboard can bring it back.",
			Properties:  map[string]any{"dashboard": pageProp, "id": str(idEx)},
			Required:    []string{"id"},
			Run:         t.removeCard,
		},
		{
			Name:        "list_dashboard_versions",
			Description: fmt.Sprintf("The stored layout versions, newest first: number, time, who, from where (web or mcp), a note and the number of cards. The newest %d are kept.", store.DashboardVersionKeep),
			Properties:  map[string]any{"dashboard": pageProp},
			Run:         t.listVersions,
		},
		{
			Name:        "get_dashboard_version",
			Description: "One stored layout version with its full layout, to compare with the current one before a rollback.",
			Properties:  map[string]any{"dashboard": pageProp, "version": intProp("Version number", 1, 1<<30)},
			Required:    []string{"version"},
			Run:         t.getVersion,
		},
		{
			Name: "rollback_dashboard", Write: true, Idempotent: true,
			Description: "Apply an older layout version again. The rollback is itself stored as a new version, so nothing is lost. Refused when the version has left the history or no longer passes the checks.",
			Properties:  map[string]any{"dashboard": pageProp, "version": intProp("Version number to apply again", 1, 1<<30)},
			Required:    []string{"version"},
			Run:         t.rollback,
		},
		{
			Name:        "list_dashboards",
			Description: "The dashboard pages (the tabs of the Status screen) in tab order: id, name, position and whether the page still has the default layout. The id goes in the dashboard argument of the other dashboard tools.",
			Run:         t.listDashboards,
		},
		{
			Name: "create_dashboard_page", Write: true,
			Description: fmt.Sprintf("Add an empty dashboard page at the end of the tabs. The id is made from the name. At most %d pages exist.", dashboard.MaxPages),
			Properties:  map[string]any{"name": str("Page name, 1 to 60 characters")},
			Required:    []string{"name"},
			Run:         t.createPage,
		},
		{
			Name: "update_dashboard_page", Write: true, Idempotent: true,
			Description: "Rename a dashboard page, move it to another place among the tabs, or both. Give name, position or both.",
			Properties: map[string]any{
				"dashboard": str("Dashboard page id, see list_dashboards"),
				"name":      str("New page name, 1 to 60 characters"),
				"position":  intProp("New place, 0 is the first tab", 0, dashboard.MaxPages-1),
			},
			Required: []string{"dashboard"},
			Run:      t.updatePage,
		},
		{
			Name: "delete_dashboard_page", Write: true, Destructive: true,
			Description: "Destructive: remove a dashboard page with its layout and its version history. This cannot be undone. The Home page cannot be deleted.",
			Properties:  map[string]any{"dashboard": str("Dashboard page id, see list_dashboards")},
			Required:    []string{"dashboard"},
			Run:         t.deletePage,
		},
	}
}

// page resolves the dashboard argument; empty is the first page.
func (t *Toolset) page(id string) (string, error) { return t.Dashboards.Resolve(id) }

// pageArg decodes the arguments of a tool that takes only the dashboard argument.
func (t *Toolset) pageArg(in json.RawMessage) (string, error) {
	var a struct {
		Dashboard string `json:"dashboard"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	return t.page(a.Dashboard)
}

func (t *Toolset) listDashboards(_ context.Context, in json.RawMessage) (string, error) {
	if err := decode(in, &struct{}{}); err != nil {
		return "", err
	}
	ps, err := t.Dashboards.Pages()
	if err != nil {
		return "", err
	}
	return asJSON(map[string]any{"pages": ps})
}

func (t *Toolset) createPage(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Name string `json:"name"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	out, err := t.Dashboards.Create(a.Name)
	if err != nil {
		return "", err
	}
	return asJSON(out)
}

func (t *Toolset) updatePage(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Dashboard string  `json:"dashboard"`
		Name      *string `json:"name"`
		Position  *int    `json:"position"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.Dashboard == "" {
		return "", errors.New("dashboard is required; list_dashboards shows the ids")
	}
	id, err := t.page(a.Dashboard)
	if err != nil {
		return "", err
	}
	ps, err := t.Dashboards.UpdatePage(id, a.Name, a.Position)
	if err != nil {
		return "", err
	}
	return asJSON(map[string]any{"pages": ps})
}

func (t *Toolset) deletePage(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Dashboard string `json:"dashboard"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.Dashboard == "" {
		return "", errors.New("dashboard is required; list_dashboards shows the ids")
	}
	id, err := t.page(a.Dashboard)
	if err != nil {
		return "", err
	}
	ps, err := t.Dashboards.DeletePage(id)
	if err != nil {
		return "", err
	}
	return asJSON(map[string]any{"pages": ps})
}

func (t *Toolset) getDashboard(_ context.Context, in json.RawMessage) (string, error) {
	id, err := t.pageArg(in)
	if err != nil {
		return "", err
	}
	d, err := t.Dashboards.Load(id)
	if err != nil {
		return "", err
	}
	vs, err := t.Dashboards.Versions(id)
	if err != nil {
		return "", err
	}
	out := map[string]any{"dashboard": d}
	if len(vs) > 0 {
		out["latestVersion"] = vs[0].N
	}
	return asJSON(out)
}

func (t *Toolset) listCardTypes(_ context.Context, in json.RawMessage) (string, error) {
	if err := decode(in, &struct{}{}); err != nil {
		return "", err
	}
	return asJSON(map[string]any{
		"grid": map[string]any{
			"columns": dashboard.Columns, "rowPx": 56, "maxRows": dashboard.MaxRows, "maxCards": dashboard.MaxCards,
			"cardIdPattern":    "1 to 40 lowercase letters, digits or dashes, unique in the layout",
			"settingsMaxBytes": dashboard.MaxSettings, "overlap": "cards may not overlap",
			"phoneOrder": "below 1024 px the cards stack in the order of the cards list",
		},
		"css": map[string]any{
			"cardMaxBytes": dashboard.MaxCardCSS, "dashboardMaxBytes": dashboard.MaxBoardCSS,
			"applied": "only while advanced mode is on in Settings > Dashboard; stored either way",
			"scope":   "card CSS is scoped to the card (:scope is the card), dashboard CSS to the dashboard",
			"refused": "unbalanced braces, comments or strings; </style, <!-- and -->; backslash escapes; @import, @charset, @namespace; expression(, javascript:, vbscript:, behavior:, -moz-binding; url() to anything but a path on this server or a data:image/ URI; image-set() and src()",
		},
		"cardTypes": dashboard.Docs(),
	})
}

func (t *Toolset) listSources(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Kind  string `json:"kind"`
		Node  string `json:"node"`
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if t.State == nil {
		return "", errors.New("no state: nothing to list")
	}
	if a.Limit <= 0 {
		a.Limit = 100
	}
	if a.Limit > 500 {
		a.Limit = 500
	}
	q := strings.ToLower(a.Query)
	match := func(parts ...string) bool {
		if q == "" {
			return true
		}
		for _, p := range parts {
			if strings.Contains(strings.ToLower(p), q) {
				return true
			}
		}
		return false
	}
	type row = map[string]any
	var out []row
	switch a.Kind {
	case "", "hosts":
		for _, h := range t.State.Hosts() {
			if match(h.ID, h.Name) {
				out = append(out, row{"id": h.ID, "name": h.Name, "state": h.State, "items": h.Items})
			}
		}
	case "containers":
		for _, n := range t.State.Nodes() {
			if n.Source == docker.Source && (n.Kind == docker.KindContainer || n.Kind == docker.KindStack) && match(n.ID, n.Name) {
				out = append(out, row{"id": n.ID, "name": n.Name, "kind": n.Kind, "host": n.Parent, "state": t.State.NodeState(n)})
			}
		}
	case "integrations":
		for _, n := range t.State.Nodes() {
			if strings.HasPrefix(n.Source, state.SourceIntegrationPrefix) && match(n.ID, n.Name) {
				out = append(out, row{"id": n.ID, "name": n.Name, "kind": n.Kind, "instance": strings.TrimPrefix(n.Source, state.SourceIntegrationPrefix), "state": t.State.NodeState(n)})
			}
		}
	case "items":
		if a.Node != "" {
			if _, ok := t.State.Node(a.Node); !ok {
				return "", fmt.Errorf("no node %q; list_dashboard_sources with kind hosts shows the ids", a.Node)
			}
			for _, it := range t.State.Items(a.Node) {
				if match(it.Key, it.Name) {
					r := row{"key": it.Key, "name": it.Name, "kind": it.Kind, "value": it.Value}
					if it.Unit != "" {
						r["unit"] = it.Unit
					}
					out = append(out, r)
				}
			}
			sort.Slice(out, func(i, j int) bool { return out[i]["key"].(string) < out[j]["key"].(string) })
			break
		}
		type agg struct {
			name, unit string
			nodes      int
		}
		byKey := map[string]*agg{}
		for _, it := range t.State.Items("") {
			if !match(it.Key, it.Name) {
				continue
			}
			g := byKey[it.Key]
			if g == nil {
				g = &agg{name: it.Name, unit: it.Unit}
				byKey[it.Key] = g
			}
			g.nodes++
		}
		keys := make([]string, 0, len(byKey))
		for k := range byKey {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			r := row{"key": k, "name": byKey[k].name, "nodes": byKey[k].nodes}
			if byKey[k].unit != "" {
				r["unit"] = byKey[k].unit
			}
			out = append(out, r)
		}
	default:
		return "", fmt.Errorf("kind %q: use hosts, containers, integrations or items", a.Kind)
	}
	more := 0
	if len(out) > a.Limit {
		more = len(out) - a.Limit
		out = out[:a.Limit]
	}
	if out == nil {
		out = []row{}
	}
	kind := a.Kind
	if kind == "" {
		kind = "hosts"
	}
	return asJSON(map[string]any{"kind": kind, "entries": out, "more": more})
}

// layoutArg is the layout argument, parsed with the server's own checks.
func layoutArg(raw json.RawMessage) (dashboard.Layout, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return dashboard.Layout{}, errors.New("layout is required")
	}
	return dashboard.Parse(raw)
}

func (t *Toolset) validateLayout(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Layout json.RawMessage `json:"layout"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	l, err := layoutArg(a.Layout)
	if err != nil {
		return asJSON(map[string]any{"valid": false, "error": err.Error()})
	}
	return asJSON(t.verdict(true, l))
}

// verdict is the answer about a layout that passed the checks.
func (t *Toolset) verdict(valid bool, l dashboard.Layout) map[string]any {
	out := map[string]any{"valid": valid, "cards": len(l.Cards), "warnings": nonNil(dashboard.Warnings(l))}
	if d, err := t.Dashboards.Settings(); err == nil && !d.Advanced && hasCSS(l) {
		out["advancedMode"] = "off: the CSS is stored but not applied until advanced mode is switched on in Settings > Dashboard"
	}
	return out
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func hasCSS(l dashboard.Layout) bool {
	if l.CSS != "" {
		return true
	}
	for _, c := range l.Cards {
		if c.CSS != "" {
			return true
		}
	}
	return false
}

// stored is the answer after a write: the version and what to look at.
func (t *Toolset) stored(out dashboard.Out) (string, error) {
	res := t.verdict(true, out.Layout)
	delete(res, "valid")
	res["stored"] = true
	res["version"] = out.Version
	res["name"] = out.Name
	return asJSON(res)
}

func (t *Toolset) applyLayout(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Dashboard string          `json:"dashboard"`
		Layout    json.RawMessage `json:"layout"`
		Name      *string         `json:"name"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	id, err := t.page(a.Dashboard)
	if err != nil {
		return "", err
	}
	l, err := layoutArg(a.Layout)
	if err != nil {
		return "", err
	}
	out, err := t.Dashboards.Apply(id, a.Name, l, t.meta(ctx, fmt.Sprintf("apply layout, %d cards", len(l.Cards))))
	if err != nil {
		return "", err
	}
	return t.stored(out)
}

// edit loads the current layout, applies one change and stores the result.
func (t *Toolset) edit(ctx context.Context, id, note string, change func(dashboard.Layout) (dashboard.Layout, error)) (string, error) {
	cur, err := t.Dashboards.Load(id)
	if err != nil {
		return "", err
	}
	next, err := change(cur.Layout)
	if err != nil {
		return "", err
	}
	out, err := t.Dashboards.Apply(id, nil, next, t.meta(ctx, note))
	if err != nil {
		return "", err
	}
	return t.stored(out)
}

type placeArgs struct {
	X *int `json:"x"`
	Y *int `json:"y"`
	W *int `json:"w"`
	H *int `json:"h"`
}

func (p placeArgs) place() dashboard.CardPlace {
	return dashboard.CardPlace{X: p.X, Y: p.Y, W: p.W, H: p.H}
}

func (t *Toolset) addCard(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		placeArgs
		Dashboard string          `json:"dashboard"`
		Type      string          `json:"type"`
		ID        string          `json:"id"`
		Settings  json.RawMessage `json:"settings"`
		CSS       string          `json:"css"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	id, err := t.page(a.Dashboard)
	if err != nil {
		return "", err
	}
	return t.edit(ctx, id, "add card "+a.Type, func(l dashboard.Layout) (dashboard.Layout, error) {
		c := dashboard.Card{ID: a.ID, Type: a.Type, Settings: a.Settings, CSS: a.CSS}
		return l.WithCard(c, a.place())
	})
}

func (t *Toolset) moveCard(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		placeArgs
		Dashboard string `json:"dashboard"`
		ID        string `json:"id"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.X == nil && a.Y == nil && a.W == nil && a.H == nil {
		return "", errors.New("give at least one of x, y, w and h")
	}
	id, err := t.page(a.Dashboard)
	if err != nil {
		return "", err
	}
	return t.edit(ctx, id, "move card "+a.ID, func(l dashboard.Layout) (dashboard.Layout, error) {
		return l.WithChange(a.ID, dashboard.CardChange{Place: a.place()})
	})
}

func (t *Toolset) updateCard(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Dashboard string           `json:"dashboard"`
		ID        string           `json:"id"`
		Settings  *json.RawMessage `json:"settings"`
		CSS       *string          `json:"css"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	if a.Settings == nil && a.CSS == nil {
		return "", errors.New("give settings, css or both")
	}
	id, err := t.page(a.Dashboard)
	if err != nil {
		return "", err
	}
	return t.edit(ctx, id, "update card "+a.ID, func(l dashboard.Layout) (dashboard.Layout, error) {
		return l.WithChange(a.ID, dashboard.CardChange{Settings: a.Settings, CSS: a.CSS})
	})
}

func (t *Toolset) removeCard(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Dashboard string `json:"dashboard"`
		ID        string `json:"id"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	id, err := t.page(a.Dashboard)
	if err != nil {
		return "", err
	}
	return t.edit(ctx, id, "remove card "+a.ID, func(l dashboard.Layout) (dashboard.Layout, error) {
		return l.WithoutCard(a.ID)
	})
}

func (t *Toolset) listVersions(_ context.Context, in json.RawMessage) (string, error) {
	id, err := t.pageArg(in)
	if err != nil {
		return "", err
	}
	vs, err := t.Dashboards.Versions(id)
	if err != nil {
		return "", err
	}
	return asJSON(map[string]any{"keep": store.DashboardVersionKeep, "versions": vs})
}

func (t *Toolset) getVersion(_ context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Dashboard string `json:"dashboard"`
		Version   int    `json:"version"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	id, err := t.page(a.Dashboard)
	if err != nil {
		return "", err
	}
	v, err := t.Dashboards.Version(id, a.Version)
	if err != nil {
		return "", err
	}
	return asJSON(v)
}

func (t *Toolset) rollback(ctx context.Context, in json.RawMessage) (string, error) {
	var a struct {
		Dashboard string `json:"dashboard"`
		Version   int    `json:"version"`
	}
	if err := decode(in, &a); err != nil {
		return "", err
	}
	id, err := t.page(a.Dashboard)
	if err != nil {
		return "", err
	}
	out, err := t.Dashboards.Rollback(id, a.Version, t.meta(ctx, ""))
	if err != nil {
		return "", err
	}
	return t.stored(out)
}
