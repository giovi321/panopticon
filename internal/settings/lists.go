package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/brokerref"
	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/store"
	"gopkg.in/yaml.v3"
)

// MergeList joins the items of the base config (a config file that could not
// be imported yet; none otherwise) with the ones saved in the database. Ids
// are unique across both: a base item with the id of a database item hides
// the database item, and the ids of the hidden items are returned. The result
// holds the base items first, then the database items that are not hidden,
// each in its own order.
func MergeList[T any](base []T, db []T, id func(T) string) (merged []T, hidden []string) {
	baseIDs := make(map[string]bool, len(base))
	for _, f := range base {
		baseIDs[id(f)] = true
	}
	merged = append(merged, base...)
	for _, d := range db {
		if baseIDs[id(d)] {
			hidden = append(hidden, id(d))
			continue
		}
		merged = append(merged, d)
	}
	return merged, hidden
}

// ListItem is one item of a list setting as the page shows it: the saved
// items. A saved item with the id of an item of the base config (a config
// file that could not be imported yet) is Hidden. A saved item the loader
// refused carries Error and is not used.
// Config holds the item as JSON; a secret in it is a reference or the name of
// a variable, never a value.
type ListItem struct {
	ID        string          `json:"id"`
	Source    string          `json:"source"` // db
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
	// check is an extra check of a decoded item, for a rule that spans its
	// fields; nil when the list has none. A saved item it refuses is not
	// saved and, at the start, not used.
	check func(any) error
	// saveCheck is an extra check of a row that is being saved, on its raw
	// object, for a reference to something outside the settings (a broker
	// integration). It does not run when saved rows are read again, so an
	// integration deleted later does not make the row unreadable. nil when
	// the list has none.
	saveCheck func(m map[string]any) error
	// fileItems are the items a config holds (the base's, or a config
	// file's for the import).
	fileItems func(c config.Config) []any
	// merge adds the decoded database items to c's list and reports the ids
	// the base hides.
	merge func(c *config.Config, db []any) []string
}

// decodeAs turns an item's JSON object into the config type T, refusing
// fields T does not have.
func decodeAs[T any](m map[string]any) (any, error) {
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
}

func kindOf[T any](path, section string, id func(map[string]any) string, tid func(T) string, field func(*config.Config) *[]T) listKind {
	return listKind{
		path: path, section: section, id: id,
		decode:  decodeAs[T],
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

// ItemError is an error about one item of a list setting, with the field of
// the item when it is known (a dotted path relative to the item, such as
// settings.chat_id). The message is Err's, which already names the item.
type ItemError struct {
	List, Item, Field string
	Err               error
}

func (e *ItemError) Error() string { return e.Err.Error() }
func (e *ItemError) Unwrap() error { return e.Err }

// fieldNamer is an error that knows which field it is about.
type fieldNamer interface{ FieldName() string }

// fieldErr is an error about the field of an item.
type fieldErr struct {
	field string
	err   error
}

func (e *fieldErr) Error() string     { return e.err.Error() }
func (e *fieldErr) Unwrap() error     { return e.err }
func (e *fieldErr) FieldName() string { return e.field }

// itemError wraps err as an ItemError of list item id, with the field err
// names, if any.
func itemError(list, id string, err error) error {
	ie := &ItemError{List: list, Item: id, Err: err}
	var fn fieldNamer
	if errors.As(err, &fn) {
		ie.Field = fn.FieldName()
	}
	return ie
}

// listKinds are the list settings saved in the database, in the order the
// Settings screen shows them.
var listKinds = []listKind{
	withSaveCheck(kindOf("channels", "channels",
		func(m map[string]any) string { return strField(m, "id") },
		func(c config.Channel) string { return c.ID },
		func(c *config.Config) *[]config.Channel { return &c.Channels }),
		func(m map[string]any) error {
			a, err := decodeAs[config.Channel](m)
			if err != nil {
				// The save reads the row again and names the problem.
				return nil
			}
			return channels.ValidateRow(a.(config.Channel))
		}),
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
	withSaveCheck(withCheck(kindOf("ai.targets", "ai-targets",
		func(m map[string]any) string { return strField(m, "id") },
		func(t config.AITarget) string { return t.ID },
		func(c *config.Config) *[]config.AITarget { return &c.AI.Targets }),
		func(a any) error { return ai.Validate(ai.FromFile(a.(config.AITarget), "ui")) }),
		func(m map[string]any) error {
			if strField(m, "type") != "mqtt" {
				return nil
			}
			if err := brokerref.Check(brokerOf(m, "mqtt")); err != nil {
				return fmt.Errorf("mqtt.broker: %w", err)
			}
			return nil
		}),
}

func withSaveCheck(k listKind, check func(map[string]any) error) listKind {
	k.saveCheck = check
	return k
}

// brokerOf reads the broker id at m[section].broker (section "" for m itself).
func brokerOf(m map[string]any, section string) string {
	if section != "" {
		sub, _ := m[section].(map[string]any)
		m = sub
	}
	return strField(m, "broker")
}

func withCheck(k listKind, check func(any) error) listKind {
	k.check = check
	return k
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

// RowSecretName is the name under which a secret of a list item is stored: a
// stored secret named in a row (secret:NAME) must be this name, so a row
// cannot read the secrets of other settings. list is the list setting's path,
// id the item's id and field the path of the *_env field in the item (for
// example settings.token_env).
func RowSecretName(list, id, field string) string { return "list:" + list + "/" + id + "/" + field }

// IsRowSecretName reports whether name is in the namespace of the secrets of
// list items.
func IsRowSecretName(name string) bool { return strings.HasPrefix(name, "list:") }

// ValidSecretName reports whether name can be a secret's name: not empty, at
// most 256 bytes, no control characters.
func ValidSecretName(name string) bool {
	if name == "" || len(name) > 256 || !utf8.ValidString(name) {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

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
		if !ValidSecretName(name) {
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
// reference, and a stored-secret reference must name the secret of that field
// of this item (RowSecretName with ns, the "list/id/" part, and the field's
// path); a URL that carries a password is refused. Errors name the field and
// never repeat the value.
func checkRowSecrets(v any, path, ns, field string) error {
	switch x := v.(type) {
	case map[string]any:
		for _, name := range slices.Sorted(maps.Keys(x)) {
			val, p, f := x[name], joinPath(path, name), joinPath(field, name)
			switch {
			case strings.HasSuffix(name, "_env"):
				if val == nil {
					continue
				}
				s, ok := val.(string)
				if !ok {
					return &fieldErr{f, fmt.Errorf("%s: %w", p, errNotRef)}
				}
				if s == "" {
					continue
				}
				kind, ref, err := parseRowRef(s)
				if err != nil {
					return &fieldErr{f, fmt.Errorf("%s: %w", p, err)}
				}
				if kind == "secret" && ref != ns+f && !targetSecretName(ns, f, ref) {
					return &fieldErr{f, fmt.Errorf("%s: a stored secret of an item must be named %s%s", p, ns, f)}
				}
			case looksSecret(name) && !emptyValue(val):
				return &fieldErr{f, fmt.Errorf("%s: a secret value cannot be stored in a row; store it as a secret and name it with a reference (secret:NAME)", p)}
			default:
				if err := checkRowSecrets(val, p, ns, f); err != nil {
					return err
				}
			}
		}
	case []any:
		for i, it := range x {
			if err := checkRowSecrets(it, fmt.Sprintf("%s[%d]", path, i), ns, fmt.Sprintf("%s[%d]", field, i)); err != nil {
				return err
			}
		}
	case string:
		if urlHasPassword(x) {
			return fmt.Errorf("%s: a URL must not carry a password; use a secret reference (secret:NAME) for it", path)
		}
	}
	return nil
}

// targetSecretName reports whether ref is the stored secret an AI target
// keeps its API key or SSH key in (ai.<id>.api_key, ai.<id>.ssh_key), named
// from the target's own id.
func targetSecretName(ns, field, ref string) bool {
	id, ok := strings.CutPrefix(ns, "list:ai.targets/")
	if !ok {
		return false
	}
	id = strings.TrimSuffix(id, "/")
	switch field {
	case "api.key_env":
		return ref == ai.SecretName(id, ai.APIKeySecret)
	case "ssh.key_env":
		return ref == ai.SecretName(id, ai.SSHKeySecret)
	}
	return false
}

// urlHasPassword reports whether s is a URL with a password in its user info.
func urlHasPassword(s string) bool {
	if !strings.Contains(s, "://") {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.User == nil {
		return false
	}
	_, has := u.User.Password()
	return has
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
func parseRow(k listKind, index int, raw json.RawMessage, saved []store.ListRow) (id string, norm json.RawMessage, err error) {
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
	if err := checkRowSecrets(m, listLabel(k.path, id), rowNS(k, id), ""); err != nil {
		return "", nil, itemError(k.path, id, err)
	}
	if k.saveCheck != nil {
		if err := k.saveCheck(m); err != nil && !sameFailure(k, id, err, saved) {
			return "", nil, itemError(k.path, id, fmt.Errorf("%s: %w", listLabel(k.path, id), err))
		}
	}
	norm, err = json.Marshal(m)
	if err != nil {
		return "", nil, err
	}
	return id, norm, nil
}

// sameFailure reports whether the saved row with this id already fails the
// save check with the same message: the row names a value that went away
// since it was saved, and this save did not change it, so it must not block
// the other rows of the list.
func sameFailure(k listKind, id string, err error, saved []store.ListRow) bool {
	for _, r := range saved {
		if r.ID != id {
			continue
		}
		old, derr := decodeJSONObject(r.Config)
		if derr != nil {
			return false
		}
		oerr := k.saveCheck(old)
		return oerr != nil && oerr.Error() == err.Error()
	}
	return false
}

// rowNS is the start of the names of an item's stored secrets.
func rowNS(k listKind, id string) string { return RowSecretName(k.path, id, "") }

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
func applyLists(cfg *config.Config, lists listSet, env *rowEnv) (map[string][]ListItem, error) {
	view := map[string][]ListItem{}
	for _, k := range listKinds {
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
	if err := checkRowSecrets(m, "", rowNS(k, row.ID), ""); err != nil {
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
	if k.check != nil {
		if err := k.check(item); err != nil {
			return nil, err
		}
	}
	return item, nil
}

// fileItemJSON is an item of a config as JSON, without the secrets the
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
// store, in order. It changes nothing. Every row is read on its own (id, no secret value,
// references), then the whole config goes through the loader's checks, so a
// list that breaks a rule across keys is refused with the loader's message.
func CandidateList(cur Effective, list string, rows []json.RawMessage) (Effective, []store.ListRow, error) {
	return CandidateListWithKeys(cur, list, rows, nil)
}

// CandidateListWithKeys is CandidateList for a caller that has just stored
// the API key of the targets in freshKeys: only their rows may name a stored
// key they did not hold before.
func CandidateListWithKeys(cur Effective, list string, rows []json.RawMessage, freshKeys []string) (Effective, []store.ListRow, error) {
	return candidateList(cur, list, rows, freshKeys)
}

// candidateList is CandidateListWithKeys.
func candidateList(cur Effective, list string, rows []json.RawMessage, freshKeys []string) (Effective, []store.ListRow, error) {
	k, ok := listKindOf(list)
	if !ok {
		return Effective{}, nil, fmt.Errorf("%s: unknown list setting", list)
	}
	type parsed struct {
		id      string
		norm    json.RawMessage
		dropped *droppedList // set for a row equal to a saved row the loader refuses
	}
	var items []parsed
	seen := map[string]bool{}
	for i, raw := range rows {
		if id, d, ok := sameAsDropped(k, cur, raw); ok {
			if seen[id] {
				return Effective{}, nil, fmt.Errorf("%s: id %q appears twice", list, id)
			}
			seen[id] = true
			items = append(items, parsed{id: id, norm: d.row.Config, dropped: &d})
			continue
		}
		id, norm, err := parseRow(k, i, raw, cur.lists[list])
		if err != nil {
			return Effective{}, nil, err
		}
		if seen[id] {
			return Effective{}, nil, fmt.Errorf("%s: id %q appears twice", list, id)
		}
		seen[id] = true
		items = append(items, parsed{id: id, norm: norm})
	}
	old := map[string]store.ListRow{}
	for _, r := range cur.lists[list] {
		old[r.ID] = r
	}
	for key, d := range cur.droppedLists {
		if strings.HasPrefix(key, list+"[") {
			old[d.row.ID] = d.row
		}
	}
	// While a config file is still read, its items run and would hide a
	// saved item of the same id: a new item may not take such an id.
	baseIDs := baseItemIDs(k, cur.base)
	var declared []string
	for _, it := range items {
		if _, had := old[it.id]; baseIDs[it.id] && !had {
			declared = append(declared, listLabel(list, it.id))
		}
	}
	if len(declared) > 0 {
		sort.Strings(declared)
		return Effective{}, nil, ErrDeclaredByFile{Keys: declared}
	}
	if list == "ai.targets" {
		for _, it := range items {
			if it.dropped == nil {
				if err := checkStoredKey(it.id, it.norm, old, freshKeys); err != nil {
					return Effective{}, nil, err
				}
			}
		}
	}
	now := time.Now().UTC()
	out := make([]store.ListRow, 0, len(items))
	use := make([]store.ListRow, 0, len(items))
	droppedNow := withoutDropped(cur.droppedLists, list)
	for i, it := range items {
		if it.dropped != nil {
			// The row the loader refuses stays as it is, still refused and
			// outside the loader run, so the list can be saved with it.
			row := it.dropped.row
			row.Position = i
			out = append(out, row)
			droppedNow = maps.Clone(droppedNow)
			if droppedNow == nil {
				droppedNow = map[string]droppedList{}
			}
			droppedNow[listLabel(list, it.id)] = droppedList{row: row, msg: it.dropped.msg}
			continue
		}
		row := store.ListRow{ID: it.id, Position: i, Config: it.norm, ManagedBy: "ui", UpdatedAt: now}
		if prev, ok := old[it.id]; ok && bytes.Equal(prev.Config, it.norm) {
			row.UpdatedAt, row.UpdatedBy = prev.UpdatedAt, prev.UpdatedBy
		}
		out = append(out, row)
		use = append(use, row)
	}
	lists := maps.Clone(cur.lists)
	if lists == nil {
		lists = listSet{}
	}
	lists[list] = use
	next := cur
	next.droppedLists = droppedNow
	next, err := rebuildWith(next, cur.rows, lists)
	if err != nil {
		return Effective{}, nil, err
	}
	return next, out, nil
}

// baseItemIDs are the ids of the items of list kind k the base config holds
// (a config file that is still read; none for the defaults), the AI targets
// of its old triage block included.
func baseItemIDs(k listKind, base config.Config) map[string]bool {
	ids := map[string]bool{}
	for _, f := range k.fileItems(base) {
		ids[k.typedID(f)] = true
	}
	if k.path == "ai.targets" {
		legacy, _ := ai.FromLegacy(base.Triage)
		for _, l := range legacy {
			ids[l.ID] = true
		}
	}
	return ids
}

// sameAsDropped finds the saved row the loader refuses that raw repeats: the
// same item as stored, or as the page shows it (secrets withheld). The page
// sends every row back, so such a row is kept as it is and not read again.
func sameAsDropped(k listKind, cur Effective, raw json.RawMessage) (string, droppedList, bool) {
	m, err := decodeJSONObject(raw)
	if err != nil {
		return "", droppedList{}, false
	}
	id := k.id(m)
	d, ok := cur.droppedLists[listLabel(k.path, id)]
	if !ok || id == "" {
		return "", droppedList{}, false
	}
	got, err := json.Marshal(m)
	if err != nil {
		return "", droppedList{}, false
	}
	for _, have := range []json.RawMessage{d.row.Config, RedactRow(d.row.Config)} {
		if want, err := normalizeObject(have); err == nil && bytes.Equal(want, got) {
			return id, d, true
		}
	}
	return "", droppedList{}, false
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
		it := ListItem{ID: d.row.ID, Source: "db", Error: d.msg, Config: RedactRow(d.row.Config), UpdatedBy: d.row.UpdatedBy}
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

// RedactRow returns a saved item with every field that could hold a secret
// itself replaced: a secret-named field with a value, a *_env field that is
// not a reference, and a URL that carries a password. Used for items the
// loader refused, which may have been written by hand, and for the copies of
// items in the audit.
func RedactRow(raw json.RawMessage) json.RawMessage {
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
		case string:
			if urlHasPassword(x) {
				return withheld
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

// RedactListRow is the redaction for the saved rows of a list: RedactRow, and
// for ai.targets also the query and credentials of an endpoint or URL, as the
// audit notes of the same fields leave them out.
func RedactListRow(list string) func(json.RawMessage) json.RawMessage {
	if list != "ai.targets" {
		return RedactRow
	}
	return func(raw json.RawMessage) json.RawMessage {
		m, err := decodeJSONObject(RedactRow(raw))
		if err != nil {
			return json.RawMessage(`{}`)
		}
		for _, block := range []string{"api", "webhook"} {
			sub, ok := m[block].(map[string]any)
			if !ok {
				continue
			}
			for _, f := range []string{"endpoint", "url"} {
				if v, ok := sub[f].(string); ok && v != withheld {
					sub[f] = ai.RedactEndpoint(v)
				}
			}
		}
		out, err := json.Marshal(m)
		if err != nil {
			return json.RawMessage(`{}`)
		}
		return out
	}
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

// WithSavedItems returns the settings with the saved items of list replaced by
// rows, read again by the loader. It is for a saved item that repeats the id
// of an item the config file declares (it stays hidden behind the file's
// item), which CandidateList refuses to create. The rows are not read as a
// submission, so the caller builds them with valid references.
func WithSavedItems(cur Effective, list string, rows []store.ListRow) (Effective, error) {
	lists := maps.Clone(cur.lists)
	if lists == nil {
		lists = listSet{}
	}
	lists[list] = slices.Clone(rows)
	return rebuildWith(cur, cur.rows, lists)
}

// SavedItems returns the saved items of a list that are in use, in order.
func (e Effective) SavedItems(list string) []store.ListRow {
	rows := slices.Clone(e.lists[list])
	sort.SliceStable(rows, func(a, b int) bool { return rows[a].Position < rows[b].Position })
	return rows
}

// checkSavedChannels runs the checks that building a channel makes on the
// saved channels in use, so a channel that cannot be built is refused here
// and not at the next start. The error names the channel and the field.
func checkSavedChannels(cfg config.Config, view map[string][]ListItem) error {
	saved := map[string]bool{}
	for _, it := range view["channels"] {
		if it.Source == "db" && !it.Hidden {
			saved[it.ID] = true
		}
	}
	for _, c := range cfg.Channels {
		if !saved[c.ID] {
			continue
		}
		// The broker is an integration resolved when the channel sends; a
		// missing one is reported then, not refused here.
		if err := channels.Check(c, true); err != nil {
			return itemError("channels", c.ID, err)
		}
	}
	return nil
}
