package settings

import "github.com/giovi321/panopticon/internal/store"

// Clear returns cur with the stored values of the given keys removed, as if
// they had never been saved: each key falls back to the environment, the file
// or its default. Keys without a stored value are ignored.
func Clear(cur Effective, keys ...string) (Effective, error) {
	return rebuild(cur, withoutRows(cur.rows, keys))
}

// withoutRows returns rows less the ones for the given keys.
func withoutRows(rows []store.StoredSetting, keys []string) []store.StoredSetting {
	drop := make(map[string]bool, len(keys))
	for _, k := range keys {
		drop[k] = true
	}
	out := make([]store.StoredSetting, 0, len(rows))
	for _, r := range rows {
		if !drop[r.Key] {
			out = append(out, r)
		}
	}
	return out
}
