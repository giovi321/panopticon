package settings

import "github.com/giovi321/panopticon/internal/store"

// Clear returns cur with the stored values of the given keys removed, as if
// they had never been saved: each key falls back to the environment, the file
// or its default. Keys without a stored value are ignored.
func Clear(cur Effective, keys ...string) (Effective, error) {
	drop := make(map[string]bool, len(keys))
	for _, k := range keys {
		drop[k] = true
	}
	rows := make([]store.StoredSetting, 0, len(cur.rows))
	for _, r := range cur.rows {
		if !drop[r.Key] {
			rows = append(rows, r)
		}
	}
	return rebuild(cur, rows)
}
