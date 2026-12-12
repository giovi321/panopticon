package settings

import (
	"maps"
	"slices"
	"strings"

	"github.com/giovi321/panopticon/internal/store"
)

// Clear returns cur with the stored values of the given keys removed, as if
// they had never been saved: each key falls back to the environment, the file
// or its default. Keys without a stored value are ignored.
func Clear(cur Effective, keys ...string) (Effective, error) {
	return rebuild(cur.forget(keys), withoutRows(cur.rows, keys))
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

// Refresh resolves cur's inputs again after a stored secret was written or
// cleared, so a hot key takes the new value. A restart-class secret keeps the
// value the process runs on and reads RestartPending while the stored secret a
// restart would use differs from it. Stored rows the loader refused before are
// tried again, one at a time in key order, and each that now resolves is
// taken back. The secret's name is not needed: every secret is read again.
func Refresh(cur Effective, _ string) (Effective, error) {
	next, err := rebuild(cur, cur.rows)
	if err != nil {
		return Effective{}, err
	}
	for _, key := range slices.Sorted(maps.Keys(cur.dropped)) {
		rows := append(slices.Clone(next.rows), cur.dropped[key].row)
		if again, err := rebuild(next.forget([]string{key}), rows); err == nil {
			next = again
		}
	}
	for _, key := range slices.Sorted(maps.Keys(cur.droppedLists)) {
		d := cur.droppedLists[key]
		path, _, _ := strings.Cut(key, "[")
		lists := maps.Clone(next.lists)
		if lists == nil {
			lists = listSet{}
		}
		lists[path] = append(slices.Clone(lists[path]), d.row)
		try := next
		try.droppedLists = maps.Clone(next.droppedLists)
		delete(try.droppedLists, key)
		if again, err := rebuildWith(try, next.rows, lists); err == nil {
			next = again
		}
	}
	return next, nil
}

// WithActor returns e with who saved the given keys recorded on their stored
// rows and on their values, so a later save or clear of other keys keeps the
// name. Keys without a stored row are ignored.
func (e Effective) WithActor(actor string, keys ...string) Effective {
	want := make(map[string]bool, len(keys))
	for _, k := range keys {
		want[k] = true
	}
	rows := make([]store.StoredSetting, len(e.rows))
	copy(rows, e.rows)
	vals := maps.Clone(e.Values)
	for i, r := range rows {
		if want[r.Key] {
			rows[i].UpdatedBy = actor
			if v, ok := vals[r.Key]; ok && v.Source == "db" {
				v.UpdatedBy = actor
				vals[r.Key] = v
			}
		}
	}
	e.rows, e.Values = rows, vals
	return e
}
