package engine

// Selects reports whether a normalized threshold rule watches the item key
// on a node of the given id, kind and tags, by the same matching as the
// evaluation.
func (r Rule) Selects(node, kind string, tags []string, key string) bool {
	if !r.Selector.Matches(node, kind, tags) {
		return false
	}
	return r.Type != TypeAvailability && glob(r.Selector.Key, key)
}
