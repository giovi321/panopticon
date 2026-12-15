package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/giovi321/panopticon/internal/integrations"
	"github.com/giovi321/panopticon/internal/store"
	"gopkg.in/yaml.v3"
)

// The reasons a key is skipped by an import.
const (
	SkipFile      = "file"
	SkipEnv       = "env"
	SkipBootstrap = "bootstrap"
	SkipVariable  = "config-file setting: name the variable in panopticon.yaml"
	// SkipFileVariable: a file row that reads a secret from a variable
	// outside PANOPTICON_INT_, which a saved row may not name.
	SkipFileVariable = "reads a variable a saved row cannot name; keep it in the file, or rename the variable to PANOPTICON_INT_<NAME>"
)

// ImportPlan is what importing a YAML document would do. Added, Changed,
// Unchanged and Skipped list key paths in order; a key is skipped when the
// environment or the config file sets it, or when only the file and the
// environment can. Rows are the stored values to write for Added and Changed.
type ImportPlan struct {
	Added, Changed, Unchanged, Skipped []string
	// SkippedWhy says why each Skipped entry was left out: SkipFile,
	// SkipEnv, SkipBootstrap or SkipVariable.
	SkippedWhy map[string]string
	Rows       []store.SettingRow
	// Lists are the list items to save: each entry is the whole saved set of
	// one list after the import.
	Lists []store.ListPut

	next *Effective // the settings after saving Rows; nil with no rows
}

// After returns the settings as they are once Rows are saved by actor, and
// false when the plan has no rows to save.
func (p ImportPlan) After(actor string) (Effective, bool) {
	if p.next == nil {
		return Effective{}, false
	}
	keys := make([]string, 0, len(p.Rows))
	for _, r := range p.Rows {
		keys = append(keys, r.Key)
	}
	next := p.next.WithActor(actor, keys...)
	for _, l := range p.Lists {
		next = next.WithListActor(l.List, actor)
	}
	return next, true
}

// secretLike matches the name of a field that holds a secret itself. A name
// ending in _env holds the name of a variable and is not matched.
var secretLike = regexp.MustCompile(`(?i)(^|_)(password|passwd|secret|token|api_?key|private_?key|passphrase|key)$`)

func looksSecret(name string) bool {
	return !strings.HasSuffix(name, "_env") && secretLike.MatchString(name)
}

// envName is a valid environment variable name.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Export writes the values stored in the database as YAML in the shape of
// panopticon.yaml, for one section or, with an empty section, for all of
// them. Values the environment or the file set are left out. List items carry
// their ids. A secret is never written: each stored secret is a comment that
// names the variable to set.
func Export(e Effective, section string) ([]byte, error) {
	if section != "" {
		known := false
		for _, s := range Sections {
			known = known || s == section
		}
		if !known {
			return nil, fmt.Errorf("unknown section %q", section)
		}
	}
	root := &yaml.Node{Kind: yaml.MappingNode}
	var comments []string
	rows := map[string]store.StoredSetting{}
	for _, r := range e.rows {
		rows[r.Key] = r
	}
	for _, k := range keys {
		if section != "" && k.Section != section {
			continue
		}
		v := e.Values[k.Path]
		switch {
		case k.Secret:
			if v.Source == "db" {
				comments = append(comments, fmt.Sprintf("# %s: set %s", k.Path, EnvName(k)))
			}
		case k.Type == "list":
			lk, ok := listKindOf(k.Path)
			if !ok {
				continue
			}
			seq, notes := exportList(e, lk)
			if seq != nil {
				setNode(root, k.Path, seq)
			}
			comments = append(comments, notes...)
		case k.Type == "map":
		case v.Source == "db" && v.Error == "":
			row, ok := rows[k.Path]
			if !ok {
				continue
			}
			typed, err := parseJSON(k, row.Value)
			if err != nil {
				continue
			}
			n := &yaml.Node{}
			if err := n.Encode(display(typed)); err != nil {
				return nil, err
			}
			setNode(root, k.Path, n)
		}
	}
	var buf bytes.Buffer
	if len(root.Content) > 0 {
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(root); err != nil {
			return nil, err
		}
		if err := enc.Close(); err != nil {
			return nil, err
		}
	} else if len(comments) == 0 {
		buf.WriteString("# nothing is stored in the database\n")
	}
	for _, c := range comments {
		buf.WriteString(c + "\n")
	}
	return buf.Bytes(), nil
}

// setNode puts n at the dotted path under root, creating the mappings on the
// way.
func setNode(root *yaml.Node, path string, n *yaml.Node) {
	parts := strings.Split(path, ".")
	cur := root
	for i, p := range parts {
		last := i == len(parts)-1
		var child *yaml.Node
		for j := 0; j+1 < len(cur.Content); j += 2 {
			if cur.Content[j].Value == p {
				child = cur.Content[j+1]
				break
			}
		}
		if child == nil {
			if last {
				child = n
			} else {
				child = &yaml.Node{Kind: yaml.MappingNode}
			}
			cur.Content = append(cur.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: p}, child)
		}
		cur = child
	}
}

// jsonValue turns the numbers of a decoded JSON value into int64 or float64,
// so they are written as numbers.
func jsonValue(v any) any {
	switch x := v.(type) {
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i
		}
		f, _ := x.Float64()
		return f
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = jsonValue(x[i])
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, y := range x {
			out[k] = jsonValue(y)
		}
		return out
	}
	return v
}

// PlanImport reads a YAML document in the shape Export writes and says what
// importing it would do on top of e. It changes nothing. The whole document is
// refused, with an error that names the key, when it holds a secret value (a
// registry secret key, or a field that holds a secret itself), a list, a key
// the registry does not know, or a value that fails its checks or the
// loader's checks together with the rest. Only one YAML document is read; a
// second one is refused, empty or not, so nothing in it is dropped unseen. An
// error about a secret names the key and never repeats the value, and secret
// values are refused before any other check; errors about other settings can
// quote the offending value.
func PlanImport(e Effective, data []byte) (ImportPlan, error) {
	return planImport(e, data, false)
}

// PlanAdopt plans copying into the database every value the config file sets
// that the database can hold: scalar settings and the items of the list
// settings. Secrets (variable names), bootstrap keys and file-only settings
// stay in the file. The copies are hidden behind the file until its lines are
// deleted, so adopting changes nothing that is in use; it only lets the file
// be trimmed without losing a value.
func PlanAdopt(e Effective) (ImportPlan, error) {
	doc, kept, err := adoptDoc(e)
	if err != nil {
		return ImportPlan{}, err
	}
	plan, err := planImport(e, doc, true)
	for _, label := range kept {
		plan.skip(label, SkipFileVariable)
	}
	return plan, err
}

// pruneEmpty drops the null and empty-collection fields that marshalling a
// config item writes for fields the file left out.
func pruneEmpty(m map[string]any) {
	for k, v := range m {
		switch x := v.(type) {
		case nil:
			delete(m, k)
		case []any:
			if len(x) == 0 {
				delete(m, k)
			}
		case map[string]any:
			pruneEmpty(x)
			if len(x) == 0 {
				delete(m, k)
			}
		}
	}
}

// fileVariableOK says whether every *_env field of a file row names a
// variable a saved row may use.
func fileVariableOK(m map[string]any) bool {
	for name, v := range m {
		switch x := v.(type) {
		case map[string]any:
			if !fileVariableOK(x) {
				return false
			}
		case string:
			if strings.HasSuffix(name, "_env") && x != "" && !strings.HasPrefix(x, integrations.EnvPrefix) {
				return false
			}
		}
	}
	return true
}

// adoptDoc is the import document of the file's adoptable values, and the
// labels of the file rows left in the file.
func adoptDoc(e Effective) ([]byte, []string, error) {
	var kept []string
	root := map[string]any{}
	set := func(path string, v any) {
		parts := strings.Split(path, ".")
		m := root
		for _, name := range parts[:len(parts)-1] {
			next, ok := m[name].(map[string]any)
			if !ok {
				next = map[string]any{}
				m[name] = next
			}
			m = next
		}
		m[parts[len(parts)-1]] = v
	}
	for _, k := range Registry() {
		if k.Type == "list" || k.Type == "map" || k.Secret || k.Class == Bootstrap || k.Deprecated {
			continue
		}
		v, ok := e.Values[k.Path]
		if !ok || v.Source != "file" {
			continue
		}
		// Sign-in off is a decision only the file or the environment makes.
		if k.Path == "auth.mode" && v.Value == "none" {
			continue
		}
		b, err := json.Marshal(v.Value)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", k.Path, err)
		}
		var plain any
		if err := json.Unmarshal(b, &plain); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", k.Path, err)
		}
		set(k.Path, plain)
	}
	for _, lk := range listKinds {
		// AI targets move with their own "Move to database", which also
		// stores the key and pins the host key.
		if lk.path == "ai.targets" {
			continue
		}
		items := lk.fileItems(e.file)
		if len(items) == 0 {
			continue
		}
		var out []any
		for _, it := range items {
			b, err := yaml.Marshal(it)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", lk.path, err)
			}
			var m map[string]any
			if err := yaml.Unmarshal(b, &m); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", lk.path, err)
			}
			pruneEmpty(m)
			if !fileVariableOK(m) {
				kept = append(kept, listLabel(lk.path, lk.typedID(it)))
				continue
			}
			out = append(out, m)
		}
		if len(out) > 0 {
			set(lk.path, out)
		}
	}
	b, err := yaml.Marshal(root)
	return b, kept, err
}

func planImport(e Effective, data []byte, adopt bool) (ImportPlan, error) {
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return ImportPlan{}, errors.New("not valid YAML: " + firstLine(err.Error()))
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return ImportPlan{}, errors.New("the import must hold one YAML document only")
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return ImportPlan{}, nil
	}
	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		return ImportPlan{}, nil
	}
	if root.Kind != yaml.MappingNode {
		return ImportPlan{}, errors.New("the document must be a mapping in the shape of panopticon.yaml")
	}
	if err := refuseSecrets(root, ""); err != nil {
		return ImportPlan{}, err
	}
	leaves := map[string]json.RawMessage{}
	listNodes := map[string]*yaml.Node{}
	if err := collectLeaves(root, "", leaves, listNodes); err != nil {
		return ImportPlan{}, err
	}
	paths := make([]string, 0, len(leaves))
	for p := range leaves {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	stored := map[string]store.StoredSetting{}
	for _, r := range e.rows {
		stored[r.Key] = r
	}

	var plan ImportPlan
	drafts := map[string]map[string]json.RawMessage{}
	for _, p := range paths {
		k, _ := Lookup(p)
		src := e.Values[p].Source
		if adopt && src == "file" {
			src = ""
		}
		if why := skipWhy(k, src); why != "" {
			plan.skip(p, why)
			continue
		}
		v, err := parseJSON(k, leaves[p])
		if err == nil {
			err = checkSaved(k, v)
		}
		if err != nil {
			return ImportPlan{}, err
		}
		if old, ok := stored[p]; ok {
			if prev, err := parseJSON(k, old.Value); err == nil && reflect.DeepEqual(prev, v) {
				plan.Unchanged = append(plan.Unchanged, p)
				continue
			}
			plan.Changed = append(plan.Changed, p)
		} else {
			plan.Added = append(plan.Added, p)
		}
		plan.Rows = append(plan.Rows, store.SettingRow{Key: p, Value: leaves[p]})
		if drafts[k.Section] == nil {
			drafts[k.Section] = map[string]json.RawMessage{}
		}
		drafts[k.Section][p] = leaves[p]
	}
	// The list items come first, so a check across keys (a paging channel
	// the import adds) sees them. Each list goes through the same checks as a
	// page save; a refusal refuses the import.
	cur := e
	for _, p := range ListPaths() {
		if node := listNodes[p]; node != nil {
			if err := planList(&plan, &cur, p, node, adopt); err != nil {
				return ImportPlan{}, err
			}
		}
	}
	// The saved rows go through the same checks as a page save, section by
	// section, each on top of the one before.
	for _, section := range Sections {
		if d := drafts[section]; len(d) > 0 {
			next, err := candidate(cur, section, d, adopt)
			if err != nil {
				return ImportPlan{}, err
			}
			cur = next
		}
	}
	if len(plan.Rows) > 0 || len(plan.Lists) > 0 {
		plan.next = &cur
	}
	return plan, nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func joinPath(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}

// refuseSecrets walks the whole document for a field that holds a secret
// itself and has a value, whatever the shape of the value (text, list,
// mapping, alias, explicitly tagged), and for a *_env field that holds
// something other than the name of a variable. Inside a list item a *_env
// field may also hold a reference (secret:NAME, env:NAME, file:NAME). The
// error names the field and never repeats the value.
func refuseSecrets(n *yaml.Node, path string) error { return refuseWalk(n, path, false, 0) }

const maxYAMLDepth = 64

// resolveAlias follows aliases to the node they stand for.
func resolveAlias(n *yaml.Node) *yaml.Node {
	for i := 0; n != nil && n.Kind == yaml.AliasNode && i < maxYAMLDepth; i++ {
		n = n.Alias
	}
	return n
}

// emptyNode reports whether a field has no value: nothing, null, an empty
// string, an empty list or mapping. An explicitly tagged value such as
// "!!null sk-x" has a value.
func emptyNode(n *yaml.Node) bool {
	n = resolveAlias(n)
	switch n.Kind {
	case yaml.ScalarNode:
		if n.Value == "" {
			return true
		}
		if n.ShortTag() == "!!null" {
			switch n.Value {
			case "~", "null", "Null", "NULL":
				return true
			}
		}
		return false
	case yaml.MappingNode, yaml.SequenceNode:
		return len(n.Content) == 0
	}
	return false
}

func refuseWalk(n *yaml.Node, path string, row bool, depth int) error {
	n = resolveAlias(n)
	if depth > maxYAMLDepth {
		return fmt.Errorf("%s: nested too deeply", path)
	}
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			name, val := n.Content[i].Value, resolveAlias(n.Content[i+1])
			if n.Content[i].ShortTag() == "!!merge" {
				// A merge key brings fields in from another mapping.
				if err := refuseWalk(val, path, row, depth+1); err != nil {
					return err
				}
				continue
			}
			p := joinPath(path, name)
			switch {
			case strings.HasSuffix(name, "_env"):
				if emptyNode(val) {
					continue
				}
				if val.Kind != yaml.ScalarNode || val.ShortTag() != "!!str" {
					return envValueError(p, row)
				}
				if row {
					if _, _, err := parseRowRef(val.Value); err == nil || envName.MatchString(val.Value) {
						continue
					}
				} else if envName.MatchString(val.Value) {
					continue
				}
				return envValueError(p, row)
			case looksSecret(name):
				if !emptyNode(val) {
					return fmt.Errorf("%s: a secret value cannot be imported; store it as a secret or set the environment variable that holds it", p)
				}
			default:
				_, isList := listKindOf(p)
				if err := refuseWalk(val, p, row || (isList && val.Kind == yaml.SequenceNode), depth+1); err != nil {
					return err
				}
			}
		}
	case yaml.SequenceNode:
		for i, item := range n.Content {
			label := fmt.Sprintf("%s[%d]", path, i)
			if it := resolveAlias(item); it.Kind == yaml.MappingNode {
				for j := 0; j+1 < len(it.Content); j += 2 {
					f, v := it.Content[j].Value, resolveAlias(it.Content[j+1])
					if (f == "id" || f == "name") && v.Kind == yaml.ScalarNode {
						label = fmt.Sprintf("%s[%s]", path, v.Value)
						break
					}
				}
			}
			if err := refuseWalk(item, label, row, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func envValueError(path string, row bool) error {
	if row {
		return fmt.Errorf("%s: %w", path, errNotRef)
	}
	return fmt.Errorf("%s: must be the name of an environment variable, not a value", path)
}

// collectLeaves maps each registry key in the document to its value as JSON.
func collectLeaves(n *yaml.Node, path string, out map[string]json.RawMessage, lists map[string]*yaml.Node) error {
	for i := 0; i+1 < len(n.Content); i += 2 {
		name, val := n.Content[i].Value, n.Content[i+1]
		p := joinPath(path, name)
		k, known := Lookup(p)
		switch {
		case known && k.Secret:
			// The value of a *_env key names a variable. It is a setting of
			// the config file, so an import notes it and stores nothing.
			if val.Kind != yaml.ScalarNode || !envName.MatchString(val.Value) {
				return fmt.Errorf("%s: must be the name of an environment variable, not a value", p)
			}
			if _, dup := out[p]; dup {
				return fmt.Errorf("%s: set twice", p)
			}
			out[p] = json.RawMessage(strconv.Quote(val.Value))
		case known && k.Type == "list" && listPathKnown(p):
			if val.Kind != yaml.SequenceNode {
				return fmt.Errorf("%s: must be a list of items", p)
			}
			if _, dup := lists[p]; dup {
				return fmt.Errorf("%s: set twice", p)
			}
			lists[p] = val
		case known && (k.Type == "list" || k.Type == "map"):
			return fmt.Errorf("%s: a %s setting cannot be imported", p, k.Type)
		case known:
			if _, dup := out[p]; dup {
				return fmt.Errorf("%s: set twice", p)
			}
			raw, err := nodeJSON(val)
			if err != nil {
				return fmt.Errorf("%s: %w", p, err)
			}
			out[p] = raw
		case val.Kind == yaml.MappingNode:
			if err := collectLeaves(val, p, out, lists); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s: unknown setting", p)
		}
	}
	return nil
}

// nodeJSON converts a scalar or a list of scalars to JSON.
func nodeJSON(n *yaml.Node) (json.RawMessage, error) {
	switch n.Kind {
	case yaml.ScalarNode:
		v, err := scalarValue(n)
		if err != nil {
			return nil, err
		}
		return json.Marshal(v)
	case yaml.SequenceNode:
		items := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			if c.Kind != yaml.ScalarNode {
				return nil, errors.New("wrong type for this setting")
			}
			v, err := scalarValue(c)
			if err != nil {
				return nil, err
			}
			items = append(items, v)
		}
		return json.Marshal(items)
	}
	return nil, errors.New("wrong type for this setting")
}

func scalarValue(n *yaml.Node) (any, error) {
	switch n.ShortTag() {
	case "!!null":
		return nil, nil
	case "!!int":
		var v int64
		if err := n.Decode(&v); err != nil {
			return nil, errors.New("wrong type for this setting")
		}
		return v, nil
	case "!!float":
		var v float64
		if err := n.Decode(&v); err != nil {
			return nil, errors.New("wrong type for this setting")
		}
		return v, nil
	case "!!bool":
		var v bool
		if err := n.Decode(&v); err != nil {
			return nil, errors.New("wrong type for this setting")
		}
		return v, nil
	}
	return n.Value, nil
}

// skipWhy is the reason an import leaves key k out, or "" when it can be
// stored. source is where the key's value comes from now.
func skipWhy(k Key, source string) string {
	switch {
	case k.Secret:
		return SkipVariable
	case k.Class == Bootstrap:
		return SkipBootstrap
	case source == "env":
		return SkipEnv
	case source == "file":
		return SkipFile
	}
	return ""
}

func (p *ImportPlan) skip(label, why string) {
	p.Skipped = append(p.Skipped, label)
	if p.SkippedWhy == nil {
		p.SkippedWhy = map[string]string{}
	}
	p.SkippedWhy[label] = why
}
