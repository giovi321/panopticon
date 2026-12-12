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

	"github.com/giovi321/panopticon/internal/store"
	"gopkg.in/yaml.v3"
)

// ImportPlan is what importing a YAML document would do. Added, Changed,
// Unchanged and Skipped list key paths in order; a key is skipped when the
// environment or the config file sets it, or when only the file and the
// environment can. Rows are the stored values to write for Added and Changed.
type ImportPlan struct {
	Added, Changed, Unchanged, Skipped []string
	Rows                               []store.SettingRow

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
	return p.next.WithActor(actor, keys...), true
}

// secretLike matches the name of a field that holds a secret itself. A name
// ending in _env holds the name of a variable and is not matched.
var secretLike = regexp.MustCompile(`(?i)(^|_)(password|passwd|secret|token|api_?key|private_?key|passphrase|key)$`)

func looksSecret(name string) bool {
	return !strings.HasSuffix(name, "_env") && secretLike.MatchString(name)
}

// envName is a valid environment variable name.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// listRow splits a stored list item key, channels[tg1], into the list path
// and the item id.
var listRow = regexp.MustCompile(`^(.+)\[([^\[\]]+)\]$`)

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
			if v.Source == "file" || v.Source == "env" {
				continue
			}
			if seq := listNode(e.rows, k.Path); seq != nil {
				setNode(root, k.Path, seq)
			}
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

// listNode builds the sequence of the stored items of the list at path, each
// with its id first. It returns nil when none is stored. A field that holds a
// secret itself is left out.
func listNode(rows []store.StoredSetting, path string) *yaml.Node {
	var seq *yaml.Node
	for _, r := range rows {
		m := listRow.FindStringSubmatch(r.Key)
		if m == nil || m[1] != path {
			continue
		}
		var fields map[string]any
		dec := json.NewDecoder(bytes.NewReader(r.Value))
		dec.UseNumber()
		if err := dec.Decode(&fields); err != nil || fields == nil {
			continue
		}
		item := &yaml.Node{Kind: yaml.MappingNode}
		add := func(name string, v any) {
			kn := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}
			vn := &yaml.Node{}
			if err := vn.Encode(v); err != nil {
				return
			}
			item.Content = append(item.Content, kn, vn)
		}
		add("id", m[2])
		names := make([]string, 0, len(fields))
		for name := range fields {
			if name != "id" && !looksSecret(name) {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		for _, name := range names {
			add(name, jsonValue(fields[name]))
		}
		if seq == nil {
			seq = &yaml.Node{Kind: yaml.SequenceNode}
		}
		seq.Content = append(seq.Content, item)
	}
	return seq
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
	if err := collectLeaves(root, "", leaves); err != nil {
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
		if s := e.Values[p].Source; k.Secret || k.Class == Bootstrap || s == "env" || s == "file" {
			plan.Skipped = append(plan.Skipped, p)
			continue
		}
		v, err := parseJSON(k, leaves[p])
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
	// The saved rows go through the same checks as a page save, section by
	// section, each on top of the one before; a refusal refuses the import.
	cur := e
	for _, section := range Sections {
		if d := drafts[section]; len(d) > 0 {
			next, err := Candidate(cur, section, d)
			if err != nil {
				return ImportPlan{}, err
			}
			cur = next
		}
	}
	if len(plan.Rows) > 0 {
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
// itself and has a value.
func refuseSecrets(n *yaml.Node, path string) error {
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			name, val := n.Content[i].Value, n.Content[i+1]
			p := joinPath(path, name)
			if strings.HasSuffix(name, "_env") && val.Kind == yaml.ScalarNode && val.Value != "" && !envName.MatchString(val.Value) {
				return fmt.Errorf("%s: must be the name of an environment variable, not a value", p)
			}
			if looksSecret(name) && val.Kind == yaml.ScalarNode && val.Tag != "!!null" && val.Value != "" {
				return fmt.Errorf("%s: a secret value cannot be imported; store it as a secret or set the environment variable that holds it", p)
			}
			if err := refuseSecrets(val, p); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		for i, item := range n.Content {
			label := fmt.Sprintf("%s[%d]", path, i)
			if item.Kind == yaml.MappingNode {
				for j := 0; j+1 < len(item.Content); j += 2 {
					if f := item.Content[j].Value; (f == "id" || f == "name") && item.Content[j+1].Kind == yaml.ScalarNode {
						label = fmt.Sprintf("%s[%s]", path, item.Content[j+1].Value)
						break
					}
				}
			}
			if err := refuseSecrets(item, label); err != nil {
				return err
			}
		}
	}
	return nil
}

// collectLeaves maps each registry key in the document to its value as JSON.
func collectLeaves(n *yaml.Node, path string, out map[string]json.RawMessage) error {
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
			if err := collectLeaves(val, p, out); err != nil {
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
