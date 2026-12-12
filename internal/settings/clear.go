package settings

import (
	"maps"

	"github.com/giovi321/panopticon/internal/store"
)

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

// Refresh resolves cur's inputs again after the stored secret called name was
// written or cleared, so a hot key takes the new value. A restart-class
// secret key is marked RestartPending: the change counts from the start on,
// and a later restore of the old secret does not clear the mark.
func Refresh(cur Effective, name string) (Effective, error) {
	if k, ok := Lookup(name); ok && k.Secret && k.Class == Restart {
		pending := maps.Clone(cur.secretPending)
		if pending == nil {
			pending = map[string]bool{}
		}
		pending[name] = true
		cur.secretPending = pending
	}
	return rebuild(cur, cur.rows)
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
