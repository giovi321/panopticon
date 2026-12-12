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
		again, msg := retry(next.forget([]string{key}), rows, nil)
		if msg == "" {
			next = again
			continue
		}
		next = next.withDroppedMessage(key, msg)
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
		again, msg := retry(try, next.rows, lists)
		if msg == "" {
			next = again
			continue
		}
		next = next.withDroppedMessage(key, msg)
	}
	return next, nil
}

// retry resolves try again with rows (and lists, when given) and returns the
// result, or the message of this run when it fails. The message names a stored
// secret that cannot be opened, as it does at the start.
func retry(try Effective, rows []store.StoredSetting, lists listSet) (Effective, string) {
	opened := map[string]openState{}
	orig := try.open
	try.open = recordOpen(orig, opened)
	build := func(c Effective) (Effective, error) {
		if lists != nil {
			return rebuildWith(c, rows, lists)
		}
		return rebuild(c, rows)
	}
	again, err := build(try)
	if err == nil {
		again.open = orig
		return again, ""
	}
	err = withSecretNote(err, opened, func(o Opener) error {
		c := try
		c.open = o
		_, e := build(c)
		return e
	}, try.open)
	return Effective{}, err.Error()
}

// withDroppedMessage returns e with msg as the reason the stored row or list
// item key is not used, in the record and in the view.
func (e Effective) withDroppedMessage(key, msg string) Effective {
	if d, ok := e.dropped[key]; ok {
		e.dropped = maps.Clone(e.dropped)
		d.msg = msg
		e.dropped[key] = d
		e.Values = maps.Clone(e.Values)
		v := e.Values[key]
		v.Error = msg
		e.Values[key] = v
		return e
	}
	d, ok := e.droppedLists[key]
	if !ok {
		return e
	}
	e.droppedLists = maps.Clone(e.droppedLists)
	d.msg = msg
	e.droppedLists[key] = d
	path, _, _ := strings.Cut(key, "[")
	e.Lists = maps.Clone(e.Lists)
	items := slices.Clone(e.Lists[path])
	for i := range items {
		if items[i].Source == "db" && items[i].Error != "" && listLabel(path, items[i].ID) == key {
			items[i].Error = msg
		}
	}
	e.Lists[path] = items
	return e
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
