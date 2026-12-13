package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/giovi321/panopticon/internal/store"
	"gopkg.in/yaml.v3"
)

func listPathKnown(path string) bool {
	_, ok := listKindOf(path)
	return ok
}

// idFieldNames are the fields an exported item starts with.
func idFieldNames(k listKind) []string {
	switch k.path {
	case "probes.checks":
		return []string{"id", "node"}
	case "ingest.senders":
		return []string{"name"}
	case "probes.groups":
		return []string{"node"}
	}
	return []string{"id"}
}

// exportList builds the sequence of the saved items of a list that are in use
// and not hidden by the file, each with its id fields first. A secret field is
// left out and named in a comment instead: a stored secret as the variable to
// set, an env: reference as that variable, a file: reference as itself. Items
// that are not exported get a comment too.
func exportList(e Effective, k listKind) (*yaml.Node, []string) {
	fileIDs := map[string]bool{}
	for _, f := range k.fileItems(e.file) {
		fileIDs[k.typedID(f)] = true
	}
	rows := slices.Clone(e.lists[k.path])
	sort.SliceStable(rows, func(a, b int) bool { return rows[a].Position < rows[b].Position })
	var seq *yaml.Node
	var notes []string
	for _, row := range rows {
		label := listLabel(k.path, row.ID)
		if fileIDs[row.ID] {
			notes = append(notes, "# "+label+": hidden by a row of the config file, not exported")
			continue
		}
		m, err := decodeJSONObject(row.Config)
		if err != nil {
			continue
		}
		var refs []string
		stripSecrets(m, "", k, row.ID, label, &refs)
		item := &yaml.Node{Kind: yaml.MappingNode}
		add := func(name string, v any) {
			vn := &yaml.Node{}
			if err := vn.Encode(jsonValue(v)); err != nil {
				return
			}
			item.Content = append(item.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}, vn)
		}
		first := map[string]bool{}
		for _, name := range idFieldNames(k) {
			if v, ok := m[name]; ok {
				add(name, v)
				first[name] = true
			}
		}
		for _, name := range slices.Sorted(maps.Keys(m)) {
			if !first[name] {
				add(name, m[name])
			}
		}
		if seq == nil {
			seq = &yaml.Node{Kind: yaml.SequenceNode}
		}
		seq.Content = append(seq.Content, item)
		notes = append(notes, refs...)
	}
	for _, key := range slices.Sorted(maps.Keys(e.droppedLists)) {
		if strings.HasPrefix(key, k.path+"[") {
			notes = append(notes, "# "+key+": not exported, the row is not in use")
		}
	}
	return seq, notes
}

// stripSecrets removes from m every field that holds or names a secret and
// appends a comment for each reference to refs.
func stripSecrets(v any, path string, k listKind, id, label string, refs *[]string) {
	switch x := v.(type) {
	case map[string]any:
		for _, name := range slices.Sorted(maps.Keys(x)) {
			val, p := x[name], joinPath(path, name)
			switch {
			case strings.HasSuffix(name, "_env"):
				delete(x, name)
				s, _ := val.(string)
				kind, ref, err := parseRowRef(s)
				switch {
				case err != nil:
					*refs = append(*refs, fmt.Sprintf("# %s.%s: not exported", label, p))
				case kind == "env":
					*refs = append(*refs, fmt.Sprintf("# %s.%s: set %s", label, p, ref))
				case kind == "file":
					*refs = append(*refs, fmt.Sprintf("# %s.%s: file:%s", label, p, ref))
				case targetSecretName("list:"+k.path+"/"+id+"/", p, ref):
					*refs = append(*refs, targetSecretComment(label, p, id))
				default:
					*refs = append(*refs, fmt.Sprintf("# %s.%s: set %s", label, p, rowEnvName(k, id, name)))
				}
			case looksSecret(name) && !emptyValue(val):
				delete(x, name)
				*refs = append(*refs, fmt.Sprintf("# %s.%s: not exported", label, p))
			default:
				stripSecrets(val, p, k, id, label, refs)
			}
		}
	case []any:
		for i := range x {
			stripSecrets(x[i], fmt.Sprintf("%s[%d]", path, i), k, id, label, refs)
		}
	}
}

// targetSecretComment names the variable to set for the stored key of an AI
// target when the target moves to the config file: ai.targets[<id>].api_key
// is PANOPTICON_AI_<ID>_KEY and its ssh_key PANOPTICON_AI_<ID>_SSH_KEY.
func targetSecretComment(label, field, id string) string {
	clean := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		}
		return '_'
	}, id)
	if field == "ssh.key_env" {
		return fmt.Sprintf("# %s.ssh_key: set PANOPTICON_AI_%s_SSH_KEY", label, clean)
	}
	return fmt.Sprintf("# %s.api_key: set PANOPTICON_AI_%s_KEY", label, clean)
}

// rowEnvName is the variable to set for a stored secret of an item when the
// item moves to the config file: PANOPTICON_<LIST>_<ID>_<FIELD>.
func rowEnvName(k listKind, id, field string) string {
	clean := func(s string) string {
		var b strings.Builder
		for _, r := range strings.ToUpper(s) {
			if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
				b.WriteRune(r)
			} else {
				b.WriteByte('_')
			}
		}
		return b.String()
	}
	return "PANOPTICON_" + clean(k.path) + "_" + clean(id) + "_" + clean(strings.TrimSuffix(field, "_env"))
}

// nodeValue converts a YAML node of a list item to a JSON-able value. Aliases
// and merge keys are refused: what an item holds must be written in it.
func nodeValue(n *yaml.Node, path string) (any, error) {
	switch n.Kind {
	case yaml.AliasNode:
		return nil, fmt.Errorf("%s: aliases are not accepted in a list item", path)
	case yaml.ScalarNode:
		v, err := scalarValue(n)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		return v, nil
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for i, c := range n.Content {
			v, err := nodeValue(c, fmt.Sprintf("%s[%d]", path, i))
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case yaml.MappingNode:
		out := map[string]any{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i]
			if key.Kind != yaml.ScalarNode || key.ShortTag() == "!!merge" {
				return nil, fmt.Errorf("%s: a field name must be plain text", path)
			}
			if _, dup := out[key.Value]; dup {
				return nil, fmt.Errorf("%s.%s: set twice", path, key.Value)
			}
			v, err := nodeValue(n.Content[i+1], joinPath(path, key.Value))
			if err != nil {
				return nil, err
			}
			out[key.Value] = v
		}
		return out, nil
	}
	return nil, fmt.Errorf("%s: not a value", path)
}

// refsFromNames turns a *_env field that names a variable, as the config file
// writes it, into an env: reference. Other values are left for the checks.
func refsFromNames(v any) {
	switch x := v.(type) {
	case map[string]any:
		for name, val := range x {
			if s, ok := val.(string); ok && strings.HasSuffix(name, "_env") && s != "" {
				if _, _, err := parseRowRef(s); err != nil && envName.MatchString(s) {
					x[name] = "env:" + s
				}
				continue
			}
			refsFromNames(val)
		}
	case []any:
		for _, it := range x {
			refsFromNames(it)
		}
	}
}

// carryRefs copies the *_env fields of old that the imported item does not
// have: the export leaves references out, so an import leaves them as they are.
func carryRefs(old, next map[string]any) {
	for name, ov := range old {
		nv, has := next[name]
		switch {
		case strings.HasSuffix(name, "_env"):
			if !has {
				next[name] = ov
			}
		case has:
			om, ok1 := ov.(map[string]any)
			nm, ok2 := nv.(map[string]any)
			if ok1 && ok2 {
				carryRefs(om, nm)
			}
		}
	}
}

// planList adds the items of one list in an import to plan and to cur. An
// item is Skipped when the config file declares its id, Unchanged when it
// equals the saved item, Changed when it differs and Added when it is new.
// Saved items the import does not name stay as they are.
func planList(plan *ImportPlan, cur *Effective, list string, node *yaml.Node, adopt bool) error {
	k, _ := listKindOf(list)
	fileIDs := map[string]bool{}
	for _, f := range k.fileItems(cur.file) {
		fileIDs[k.typedID(f)] = true
	}
	existing := map[string]store.ListRow{}
	rows := slices.Clone(cur.lists[list])
	sort.SliceStable(rows, func(a, b int) bool { return rows[a].Position < rows[b].Position })
	// Saved items the loader refuses are part of the list: they stay, and an
	// imported item with their id replaces them.
	for key, d := range cur.droppedLists {
		if strings.HasPrefix(key, list+"[") {
			rows = append(rows, d.row)
		}
	}
	sort.SliceStable(rows, func(a, b int) bool { return rows[a].Position < rows[b].Position })
	nextPos := 0
	for _, r := range rows {
		existing[r.ID] = r
		nextPos = max(nextPos, r.Position+1)
	}
	replaced := map[string]json.RawMessage{}
	var added []string
	addedRaw := map[string]json.RawMessage{}
	seen := map[string]bool{}
	for i, item := range node.Content {
		if item.Kind != yaml.MappingNode {
			return fmt.Errorf("%s[%d]: a list item must be a mapping", list, i)
		}
		v, err := nodeValue(item, fmt.Sprintf("%s[%d]", list, i))
		if err != nil {
			return err
		}
		m := v.(map[string]any)
		refsFromNames(m)
		raw, err := json.Marshal(m)
		if err != nil {
			return err
		}
		id, _, err := parseRow(k, i, raw, nil)
		if err != nil {
			return err
		}
		if seen[id] {
			return fmt.Errorf("%s: id %q appears twice", list, id)
		}
		seen[id] = true
		label := listLabel(list, id)
		if fileIDs[id] && !adopt {
			plan.skip(label, SkipFile)
			continue
		}
		old, had := existing[id]
		if had {
			if om, err := decodeJSONObject(old.Config); err == nil {
				carryRefs(om, m)
			}
		}
		norm, err := json.Marshal(m)
		if err != nil {
			return err
		}
		switch {
		case !had:
			plan.Added = append(plan.Added, label)
			added = append(added, id)
			addedRaw[id] = norm
		default:
			if oldNorm, err := normalizeObject(old.Config); err == nil && bytes.Equal(oldNorm, norm) {
				plan.Unchanged = append(plan.Unchanged, label)
				continue
			}
			plan.Changed = append(plan.Changed, label)
			replaced[id] = norm
		}
	}
	if len(added) == 0 && len(replaced) == 0 {
		return nil
	}
	var all []json.RawMessage
	for _, r := range rows {
		if n, ok := replaced[r.ID]; ok {
			all = append(all, n)
		} else {
			all = append(all, r.Config)
		}
	}
	for _, id := range added {
		all = append(all, addedRaw[id])
	}
	next, out, err := candidateList(*cur, list, all, nil, adopt)
	if err != nil {
		return err
	}
	// Only the items that changed are written; the others, and saved items
	// the loader does not use, stay as they are.
	// A replaced item keeps its saved position; a new one goes after every
	// saved item, so positions stay unique.
	put := store.ListPut{List: list, Keep: true, Redact: RedactListRow(list)}
	for _, r := range out {
		if _, ok := replaced[r.ID]; ok {
			r.Position = existing[r.ID].Position
			put.Rows = append(put.Rows, r)
		} else if _, ok := addedRaw[r.ID]; ok {
			r.Position = nextPos
			nextPos++
			put.Rows = append(put.Rows, r)
		}
	}
	plan.Lists = append(plan.Lists, put)
	*cur = next
	return nil
}

func normalizeObject(raw json.RawMessage) (json.RawMessage, error) {
	m, err := decodeJSONObject(raw)
	if err != nil {
		return nil, errors.New("not an object")
	}
	return json.Marshal(m)
}
