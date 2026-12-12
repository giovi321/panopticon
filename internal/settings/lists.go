package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/store"
	"gopkg.in/yaml.v3"
)

// MergeList joins the items a config file declares with the ones saved in the
// database. Ids are unique across both: a file item with the id of a database
// item hides the database item, and the ids of the hidden items are returned.
// The result holds the file items first, then the database items that are not
// hidden, each in its own order.
func MergeList[T any](file []T, db []T, id func(T) string) (merged []T, hidden []string) {
	fileIDs := make(map[string]bool, len(file))
	for _, f := range file {
		fileIDs[id(f)] = true
	}
	merged = append(merged, file...)
	for _, d := range db {
		if fileIDs[id(d)] {
			hidden = append(hidden, id(d))
			continue
		}
		merged = append(merged, d)
	}
	return merged, hidden
}

// ListItem is one item of a list setting as the page shows it: the file's
// items first, then the saved ones. A saved item with the id of a file item is
// Hidden. A saved item the loader refused carries Error and is not used.
// Config holds the item as JSON; a secret in it is a reference or the name of
// a variable, never a value.
type ListItem struct {
	ID        string          `json:"id"`
	Source    string          `json:"source"` // file or db
	Hidden    bool            `json:"hidden"`
	Error     string          `json:"error,omitempty"`
	Config    json.RawMessage `json:"config"`
	UpdatedAt string          `json:"updatedAt,omitempty"`
	UpdatedBy string          `json:"updatedBy,omitempty"`
}

// listSet holds the saved items of the lists, by list path.
type listSet map[string][]store.ListRow

type droppedList struct {
	row store.ListRow
	msg string
}

// listKind says how one list setting reads and writes its items.
type listKind struct {
	path, section string
	// id reads the item's id from its JSON object; empty when it lacks one.
	id func(m map[string]any) string
	// decode turns the item's JSON object into the config type.
	decode func(m map[string]any) (any, error)
	// typedID is the id of a decoded item.
	typedID func(any) string
	// fileItems are the config file's items.
	fileItems func(c config.Config) []any
	// merge adds the decoded database items to c's list and reports the ids
	// the file hides.
	merge func(c *config.Config, db []any) []string
}

func kindOf[T any](path, section string, id func(map[string]any) string, tid func(T) string, field func(*config.Config) *[]T) listKind {
	return listKind{
		path: path, section: section, id: id,
		decode: func(m map[string]any) (any, error) {
			var t T
			b, err := yaml.Marshal(jsonValue(m))
			if err != nil {
				return nil, err
			}
			dec := yaml.NewDecoder(bytes.NewReader(b))
			dec.KnownFields(true)
			if err := dec.Decode(&t); err != nil {
				return nil, errors.New(strings.ReplaceAll(strings.TrimPrefix(err.Error(), "yaml: unmarshal errors:\n  "), "\n  ", "; "))
			}
			return t, nil
		},
		typedID: func(a any) string { return tid(a.(T)) },
		fileItems: func(c config.Config) []any {
			var out []any
			for _, t := range *field(&c) {
				out = append(out, t)
			}
			return out
		},
		merge: func(c *config.Config, db []any) []string {
			typed := make([]T, 0, len(db))
			for _, d := range db {
				typed = append(typed, d.(T))
			}
			f := field(c)
			merged, hidden := MergeList(*f, typed, tid)
			*f = merged
			return hidden
		},
	}
}

func strField(m map[string]any, name string) string {
	s, _ := m[name].(string)
	return s
}

// listKinds are the list settings saved in the database, in the order the
// Settings screen shows them.
var listKinds = []listKind{
	kindOf("channels", "channels",
		func(m map[string]any) string { return strField(m, "id") },
		func(c config.Channel) string { return c.ID },
		func(c *config.Config) *[]config.Channel { return &c.Channels }),
	kindOf("probes.checks", "probes",
		func(m map[string]any) string {
			if n, id := strField(m, "node"), strField(m, "id"); n != "" && id != "" {
				return n + "/" + id
			}
			return ""
		},
		func(p config.ProbeCheck) string { return p.Node + "/" + p.ID },
		func(c *config.Config) *[]config.ProbeCheck { return &c.Probes.Checks }),
	kindOf("probes.groups", "probes",
		func(m map[string]any) string { return strField(m, "node") },
		func(g config.ProbeGroup) string { return g.Node },
		func(c *config.Config) *[]config.ProbeGroup { return &c.Probes.Groups }),
	kindOf("ingest.senders", "general",
		func(m map[string]any) string { return strField(m, "name") },
		func(s config.Sender) string { return s.Name },
		func(c *config.Config) *[]config.Sender { return &c.Ingest.Senders }),
}

func listKindOf(path string) (listKind, bool) {
	for _, k := range listKinds {
		if k.path == path {
			return k, true
		}
	}
	return listKind{}, false
}

// ListPaths are the list settings saved in the database.
func ListPaths() []string {
	out := make([]string, 0, len(listKinds))
	for _, k := range listKinds {
		out = append(out, k.path)
	}
	return out
}

// ListsOfSection are the list settings of a page.
func ListsOfSection(section string) []string {
	var out []string
	for _, k := range listKinds {
		if k.section == section {
			out = append(out, k.path)
		}
	}
	return out
}

// listLabel names an item in messages.
func listLabel(path, id string) string { return path + "[" + id + "]" }

// ---- references ----

var secretRefName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

// errNotRef is the message for a secret field that does not hold a reference.
// It never repeats the value: what a user typed there may be the secret.
var errNotRef = errors.New("must be a reference to a secret: secret:NAME, env:" + integrations.EnvPrefix + "NAME or file:NAME, never the secret itself")

// parseRowRef reads the secret reference in a saved item.
func parseRowRef(s string) (kind, name string, err error) {
	kind, name, ok := strings.Cut(s, ":")
	if !ok {
		return "", "", errNotRef
	}
	switch kind {
	case "secret":
		if !secretRefName.MatchString(name) {
			return "", "", errNotRef
		}
	case "env", "file":
		if _, err := integrations.ParseSecretRef(s); err != nil {
			return "", "", errNotRef
		}
	default:
		return "", "", errNotRef
	}
	return kind, name, nil
}

// checkRowSecrets walks a saved item. A field that holds a secret itself with
// a value is refused whatever its shape; a field named *_env must hold a
// reference. Errors name the field and never repeat the value.
func checkRowSecrets(v any, path string) error {
	switch x := v.(type) {
	case map[string]any:
		for _, name := range slices.Sorted(maps.Keys(x)) {
			val, p := x[name], joinPath(path, name)
			switch {
			case strings.HasSuffix(name, "_env"):
				if val == nil {
					continue
				}
				s, ok := val.(string)
				if !ok {
					return fmt.Errorf("%s: %w", p, errNotRef)
				}
				if s == "" {
					continue
				}
				if _, _, err := parseRowRef(s); err != nil {
					return fmt.Errorf("%s: %w", p, err)
				}
			case looksSecret(name) && !emptyValue(val):
				return fmt.Errorf("%s: a secret value cannot be stored in a row; store it as a secret and name it with a reference (secret:NAME)", p)
			default:
				if err := checkRowSecrets(val, p); err != nil {
					return err
				}
			}
		}
	case []any:
		for i, it := range x {
			if err := checkRowSecrets(it, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func emptyValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

// ---- reading and writing rows ----

// parseRow reads one submitted item: a JSON object with an id and no secret
// value. It returns the id and the item in its stored form (compact, keys in
// order, numbers as written).
func parseRow(k listKind, index int, raw json.RawMessage) (id string, norm json.RawMessage, err error) {
	label := fmt.Sprintf("%s[%d]", k.path, index)
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return "", nil, fmt.Errorf("%s: a row must be a JSON object", label)
	}
	if dec.More() {
		return "", nil, fmt.Errorf("%s: a row must be one JSON object", label)
	}
	id = k.id(m)
	if id == "" {
		return "", nil, fmt.Errorf("%s: the row has no id (%s)", label, idFields(k))
	}
	if err := checkRowSecrets(m, listLabel(k.path, id)); err != nil {
		return "", nil, err
	}
	norm, err = json.Marshal(m)
	if err != nil {
		return "", nil, err
	}
	return id, norm, nil
}

func idFields(k listKind) string {
	switch k.path {
	case "probes.checks":
		return "node and id"
	case "ingest.senders":
		return "name"
	case "probes.groups":
		return "node"
	}
	return "id"
}

func decodeJSONObject(raw json.RawMessage) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return nil, errors.New("not a JSON object")
	}
	return m, nil
}

// rowEnv reads the secrets the references of saved items name, for the loader.
// The loader reads a secret through a variable name, so each reference is
// turned into one: env:NAME is NAME, the others are stand-in names whose
// values are held in stored.
type rowEnv struct {
	open       Opener
	secretsDir string
	getenv     func(string) string
	stored     map[string]string // stand-in name -> plain value
	notes      map[string]string // stand-in name -> why there is no value
	labels     map[string]string // stand-in name -> the reference as written
}

const (
	rowSecretPrefix = secretPrefix + "row:"
	rowFilePrefix   = "panopticon-file-secret:"
)

func (r *rowEnv) loaderName(kind, name string) string {
	switch kind {
	case "env":
		return name
	case "secret":
		ln := rowSecretPrefix + name
		r.labels[ln] = "secret:" + name
		if r.open == nil {
			r.notes[ln] = "it is not stored"
			return ln
		}
		plain, found, err := r.open(name)
		switch {
		case err != nil:
			r.notes[ln] = unreadableRowNote(err)
		case !found:
			r.notes[ln] = "it is not stored"
		default:
			r.stored[ln] = plain
		}
		return ln
	}
	ln := rowFilePrefix + name
	r.labels[ln] = "file:" + name
	sec := integrations.Secrets{Getenv: r.getenv, Dir: r.secretsDir}
	if v, err := sec.Resolve("file:" + name); err != nil {
		r.notes[ln] = strings.TrimPrefix(err.Error(), "file:"+name+": ")
	} else {
		r.stored[ln] = v
	}
	return ln
}

func unreadableRowNote(err error) string {
	switch {
	case errors.Is(err, sealing.ErrWrongKey):
		return "it was stored with another " + sealing.KeyEnv + "; start with the old key, or enter it again"
	case errors.Is(err, sealing.ErrNoKey):
		return sealing.KeyEnv + " is not set or not usable"
	case errors.Is(err, sealing.ErrCorrupt):
		return "it is damaged; enter it again"
	}
	return "it cannot be read"
}

// translate replaces every reference in a saved item by the name the loader
// reads.
func (r *rowEnv) translate(v any) (any, error) {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for name, val := range x {
			if s, ok := val.(string); ok && strings.HasSuffix(name, "_env") && s != "" {
				kind, ref, err := parseRowRef(s)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", name, err)
				}
				out[name] = r.loaderName(kind, ref)
				continue
			}
			t, err := r.translate(val)
			if err != nil {
				return nil, err
			}
			out[name] = t
		}
		return out, nil
	case []any:
		out := make([]any, len(x))
		for i := range x {
			t, err := r.translate(x[i])
			if err != nil {
				return nil, err
			}
			out[i] = t
		}
		return out, nil
	}
	return v, nil
}

// rewrite puts the references back into a loader message that names a
// stand-in variable, and says why a secret that could not be read is not
// usable.
func (r *rowEnv) rewrite(err error) error {
	msg := err.Error()
	if !strings.Contains(msg, rowSecretPrefix) && !strings.Contains(msg, rowFilePrefix) {
		return err
	}
	for ln, label := range r.labels {
		if note := r.notes[ln]; note != "" {
			re := regexp.MustCompile(`environment variable ` + regexp.QuoteMeta(ln) + `( is empty( or shorter than [0-9]+ characters)?)?`)
			msg = re.ReplaceAllString(msg, label+" cannot be used: "+note)
		}
		msg = strings.ReplaceAll(msg, "environment variable "+ln, label)
		msg = strings.ReplaceAll(msg, ln, label)
	}
	return errors.New(msg)
}

func newRowEnv(open Opener, getenv func(string) string, secretsDir string, stored map[string]string) *rowEnv {
	return &rowEnv{open: open, getenv: getenv, secretsDir: secretsDir, stored: stored,
		notes: map[string]string{}, labels: map[string]string{}}
}

// applyLists merges the saved items of every list into cfg's lists and
// returns what each list looks like for the page. A saved item that cannot be
// read (not an object, a literal secret, a reference that is malformed, an
// unknown field, an id that does not match the row) is an error naming the
// item; the loader's checks run afterwards on the whole config.
func applyLists(cfg *config.Config, file config.Config, lists listSet, env *rowEnv) (map[string][]ListItem, error) {
	view := map[string][]ListItem{}
	for _, k := range listKinds {
		for _, f := range k.fileItems(file) {
			view[k.path] = append(view[k.path], ListItem{ID: k.typedID(f), Source: "file", Config: fileItemJSON(f)})
		}
		rows := slices.Clone(lists[k.path])
		if len(rows) == 0 {
			continue
		}
		sort.SliceStable(rows, func(a, b int) bool { return rows[a].Position < rows[b].Position })
		typed := make([]any, 0, len(rows))
		for _, row := range rows {
			item, err := decodeRow(k, row, env)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", listLabel(k.path, row.ID), err)
			}
			typed = append(typed, item)
		}
		hidden := map[string]bool{}
		for _, id := range k.merge(cfg, typed) {
			hidden[id] = true
		}
		for _, row := range rows {
			it := ListItem{ID: row.ID, Source: "db", Hidden: hidden[row.ID], Config: row.Config, UpdatedBy: row.UpdatedBy}
			if !row.UpdatedAt.IsZero() {
				it.UpdatedAt = row.UpdatedAt.UTC().Format(time.RFC3339)
			}
			view[k.path] = append(view[k.path], it)
		}
	}
	return view, nil
}

// decodeRow turns one saved item into the config type, reading its secrets.
func decodeRow(k listKind, row store.ListRow, env *rowEnv) (any, error) {
	m, err := decodeJSONObject(row.Config)
	if err != nil {
		return nil, err
	}
	if id := k.id(m); id != row.ID {
		return nil, errors.New("the stored item does not match its id")
	}
	if err := checkRowSecrets(m, ""); err != nil {
		return nil, err
	}
	t, err := env.translate(m)
	if err != nil {
		return nil, err
	}
	item, err := k.decode(t.(map[string]any))
	if err != nil {
		return nil, err
	}
	if k.typedID(item) != row.ID {
		return nil, errors.New("the stored item does not match its id")
	}
	return item, nil
}

// fileItemJSON shows an item of the config file, without the secrets the
// loader read (only variable names remain) and without empty fields.
func fileItemJSON(item any) json.RawMessage {
	b, err := yaml.Marshal(item)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	var m map[string]any
	if yaml.Unmarshal(b, &m) != nil {
		return json.RawMessage(`{}`)
	}
	for name, v := range m {
		if v == nil {
			delete(m, name)
		}
	}
	out, err := json.Marshal(m)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return out
}

// ---- saving ----

// CandidateList returns the settings as they would be after replacing the
// saved items of one list with rows (each a JSON object), and the rows to
// store, in order. It changes nothing. Items the config file declares are
// read only: a row with the id of a file item is refused with ErrNotEditable
// (keys list[id]), unless a saved item with that id already exists and only
// the file hides it. Every row is read on its own (id, no secret value,
// references), then the whole config goes through the loader's checks, so a
// list that breaks a rule across keys is refused with the loader's message.
func CandidateList(cur Effective, list string, rows []json.RawMessage) (Effective, []store.ListRow, error) {
	k, ok := listKindOf(list)
	if !ok {
		return Effective{}, nil, fmt.Errorf("%s: unknown list setting", list)
	}
	type parsed struct {
		id   string
		norm json.RawMessage
	}
	var items []parsed
	seen := map[string]bool{}
	for i, raw := range rows {
		id, norm, err := parseRow(k, i, raw)
		if err != nil {
			return Effective{}, nil, err
		}
		if seen[id] {
			return Effective{}, nil, fmt.Errorf("%s: id %q appears twice", list, id)
		}
		seen[id] = true
		items = append(items, parsed{id, norm})
	}
	fileIDs := map[string]bool{}
	for _, f := range k.fileItems(cur.file) {
		fileIDs[k.typedID(f)] = true
	}
	old := map[string]store.ListRow{}
	for _, r := range cur.lists[list] {
		old[r.ID] = r
	}
	var blocked []string
	for _, it := range items {
		if _, had := old[it.id]; fileIDs[it.id] && !had {
			blocked = append(blocked, listLabel(list, it.id))
		}
	}
	if len(blocked) > 0 {
		sort.Strings(blocked)
		return Effective{}, nil, ErrNotEditable{Keys: blocked}
	}
	now := time.Now().UTC()
	out := make([]store.ListRow, 0, len(items))
	for i, it := range items {
		row := store.ListRow{ID: it.id, Position: i, Config: it.norm, ManagedBy: "ui", UpdatedAt: now}
		if prev, ok := old[it.id]; ok && bytes.Equal(prev.Config, it.norm) {
			row.UpdatedAt, row.UpdatedBy = prev.UpdatedAt, prev.UpdatedBy
		}
		out = append(out, row)
	}
	lists := maps.Clone(cur.lists)
	if lists == nil {
		lists = listSet{}
	}
	lists[list] = out
	next := cur
	next.droppedLists = withoutDropped(cur.droppedLists, list)
	next, err := rebuildWith(next, cur.rows, lists)
	if err != nil {
		return Effective{}, nil, err
	}
	return next, out, nil
}

// withoutDropped returns d without the dropped items of one list.
func withoutDropped(d map[string]droppedList, list string) map[string]droppedList {
	if len(d) == 0 {
		return d
	}
	out := map[string]droppedList{}
	for key, v := range d {
		if !strings.HasPrefix(key, list+"[") {
			out[key] = v
		}
	}
	return out
}

// WithListActor returns e with who saved the items of list that have no actor
// yet, on the stored rows and in the view, so a later save keeps the name.
func (e Effective) WithListActor(list, actor string) Effective {
	rows := slices.Clone(e.lists[list])
	changed := map[string]bool{}
	for i := range rows {
		if rows[i].UpdatedBy == "" {
			rows[i].UpdatedBy = actor
			changed[rows[i].ID] = true
		}
	}
	lists := maps.Clone(e.lists)
	if lists == nil {
		lists = listSet{}
	}
	lists[list] = rows
	view := maps.Clone(e.Lists)
	items := slices.Clone(view[list])
	for i := range items {
		if items[i].Source == "db" && changed[items[i].ID] {
			items[i].UpdatedBy = actor
		}
	}
	view[list] = items
	e.lists, e.Lists = lists, view
	return e
}

// BadLists lists, in order, the saved list items the loader refused, as
// list[id]; the item's Error in Lists says why.
func (e Effective) BadLists() []string {
	var out []string
	for key := range e.droppedLists {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

// markDroppedLists adds the saved items the loader refused to the view, each
// with its message, in their saved position after the items in use.
func markDroppedLists(view map[string][]ListItem, dropped map[string]droppedList) map[string][]ListItem {
	if len(dropped) == 0 {
		return view
	}
	out := maps.Clone(view)
	if out == nil {
		out = map[string][]ListItem{}
	}
	for _, key := range slices.Sorted(maps.Keys(dropped)) {
		d := dropped[key]
		path, _, _ := strings.Cut(key, "[")
		it := ListItem{ID: d.row.ID, Source: "db", Error: d.msg, Config: redactRow(d.row.Config), UpdatedBy: d.row.UpdatedBy}
		if !d.row.UpdatedAt.IsZero() {
			it.UpdatedAt = d.row.UpdatedAt.UTC().Format(time.RFC3339)
		}
		out[path] = append(slices.Clone(out[path]), it)
	}
	return out
}

// Option changes how Resolve reads its inputs.
type Option func(*resolveOptions)

type resolveOptions struct{ lists listSet }

// WithLists gives Resolve the saved items of the list settings, by list path.
func WithLists(lists map[string][]store.ListRow) Option {
	return func(o *resolveOptions) { o.lists = lists }
}

// withheld stands in for a value that may be a secret.
const withheld = "(withheld)"

// redactRow returns a saved item with every field that could hold a secret
// itself replaced: a secret-named field with a value, and a *_env field that
// is not a reference. Used for items the loader refused, which may have been
// written by hand.
func redactRow(raw json.RawMessage) json.RawMessage {
	m, err := decodeJSONObject(raw)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	var walk func(v any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			for name, val := range x {
				switch {
				case strings.HasSuffix(name, "_env"):
					if s, ok := val.(string); ok && s != "" {
						if _, _, err := parseRowRef(s); err == nil {
							continue
						}
					}
					if !emptyValue(val) {
						x[name] = withheld
					}
				case looksSecret(name) && !emptyValue(val):
					x[name] = withheld
				default:
					x[name] = walk(val)
				}
			}
		case []any:
			for i := range x {
				x[i] = walk(x[i])
			}
		}
		return v
	}
	out, err := json.Marshal(walk(m))
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return out
}

// ListSource is the part of the store StoredLists reads.
type ListSource interface {
	ListRows(list string) ([]store.ListRow, error)
}

// StoredLists reads the saved items of every list setting, for WithLists.
func StoredLists(src ListSource) (map[string][]store.ListRow, error) {
	out := map[string][]store.ListRow{}
	for _, p := range ListPaths() {
		rows, err := src.ListRows(p)
		if err != nil {
			return nil, fmt.Errorf("read saved %s: %w", p, err)
		}
		if len(rows) > 0 {
			out[p] = rows
		}
	}
	return out, nil
}

// SavedItems returns the saved items of a list that are in use, in order.
func (e Effective) SavedItems(list string) []store.ListRow {
	rows := slices.Clone(e.lists[list])
	sort.SliceStable(rows, func(a, b int) bool { return rows[a].Position < rows[b].Position })
	return rows
}
