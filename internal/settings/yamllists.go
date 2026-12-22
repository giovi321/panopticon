package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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
// item is Unchanged when it equals the saved item, Changed when it differs
// and Added when it is new. Saved items the import does not name stay as they
// are.
func planList(plan *ImportPlan, cur *Effective, list string, node *yaml.Node, freshKeys []string) error {
	k, _ := listKindOf(list)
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
	baseIDs := baseItemIDs(k, cur.base)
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
		case !had && baseIDs[id]:
			plan.skip(label, SkipDeclared)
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
	next, out, err := candidateList(*cur, list, all, freshKeys)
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
