package config

import (
	"strconv"

	"gopkg.in/yaml.v3"
)

// Sources records which keys the config file sets, so a value that equals its
// default can still be told apart from a key that is absent.
type Sources struct {
	paths map[string]bool
}

// InFile reports whether the file sets the key at path. Path elements are
// joined with dots; a list item is addressed by its id, as in channels[tg1].
// Parent mappings and list items count as set when any child is.
func (s Sources) InFile(path string) bool { return s.paths[path] }

// listIDFields are the keys that identify a list item, in order of preference.
var listIDFields = []string{"id", "name", "node"}

func collectSources(n *yaml.Node, prefix string, out map[string]bool) {
	switch n.Kind {
	case yaml.DocumentNode:
		for _, c := range n.Content {
			collectSources(c, prefix, out)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i].Value
			if prefix != "" {
				key = prefix + "." + key
			}
			out[key] = true
			collectSources(n.Content[i+1], key, out)
		}
	case yaml.SequenceNode:
		for i, item := range n.Content {
			key := prefix + "[" + itemID(item, i) + "]"
			out[key] = true
			collectSources(item, key, out)
		}
	case yaml.AliasNode:
		if n.Alias != nil {
			collectSources(n.Alias, prefix, out)
		}
	}
}

// itemID names a list item by its id field, falling back to name, node and
// finally its position.
func itemID(item *yaml.Node, index int) string {
	if item.Kind == yaml.AliasNode && item.Alias != nil {
		item = item.Alias
	}
	if item.Kind == yaml.MappingNode {
		for _, f := range listIDFields {
			for i := 0; i+1 < len(item.Content); i += 2 {
				if item.Content[i].Value == f && item.Content[i+1].Kind == yaml.ScalarNode && item.Content[i+1].Value != "" {
					return item.Content[i+1].Value
				}
			}
		}
	}
	return strconv.Itoa(index)
}
