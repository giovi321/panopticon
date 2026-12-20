package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/store"
)

// Resolved is the effective value of one key and where it came from.
type Resolved struct {
	// Value is nil for list keys, which live in their own rows. A secret key
	// holds the name of the variable, never the secret. Durations are text.
	Value any
	// Source is env, db or default.
	Source string
	// EnvName is the variable that sets the key; empty for lists.
	EnvName              string
	UpdatedAt, UpdatedBy string
	// RestartPending is set when a restart-class key was changed after the
	// start and the running config still has the old value.
	RestartPending bool
	// Unreadable is set for a secret key whose stored secret cannot be opened
	// (another key, no key, damaged); the key then reads as unset.
	Unreadable bool
	// Error is set when a stored or environment value was not used: it failed
	// its checks, or the loader treats it as unset. The key then reads as
	// default.
	Error string
	// Overridden is set when a stored value exists that the environment
	// hides.
	Overridden bool
}

// Effective is the config the services run on plus the source of every key.
type Effective struct {
	Config config.Config
	Values map[string]Resolved
	// Lists shows each list setting: the saved items, those the loader
	// refused with their error.
	Lists map[string][]ListItem

	// base is the config the environment and the stored rows apply to:
	// config.Default normally, a config file the start could not import yet
	// otherwise.
	base    config.Config
	getenv  func(string) string
	open    Opener
	rows    []store.StoredSetting // stored values now
	runRows []store.StoredSetting // stored values the running config was built from
	running map[string]any        // restart-class values at the start
	// opened records what open returned at the start for each secret key it
	// was asked for (found and error only); a restart-class secret's plain
	// value stays in Config.
	opened map[string]openState
	// dropped holds the stored rows the loader refused, with its message,
	// until the key is saved or cleared or a Refresh admits the row again.
	dropped map[string]droppedRow
	// lists are the saved list items in use (hidden ones included);
	// droppedLists are the ones the loader refused, by list[id].
	lists        listSet
	droppedLists map[string]droppedList
}

type openState struct {
	found bool
	err   error
}

type droppedRow struct {
	row store.StoredSetting
	msg string
}

// ErrNotEditable is returned for a draft that names keys the page cannot
// change: set in the environment, or bootstrap keys.
type ErrNotEditable struct{ Keys []string }

func (e ErrNotEditable) Error() string {
	return "not editable here (set in the environment): " + strings.Join(e.Keys, ", ")
}

// ErrDeclaredByFile is returned for a list item whose id an item of a config
// file that is still read (not imported yet) uses: the file's item would hide
// the saved one.
type ErrDeclaredByFile struct{ Keys []string }

func (e ErrDeclaredByFile) Error() string {
	return "the config file still declares " + strings.Join(e.Keys, ", ") +
		": it is read until it can be imported (see the notice at the top of Settings); use another id"
}

// derived are keys whose default is taken from another key at load time. A
// value the loader derived from the other keys must be derived again when a
// stored value changes those.
var derived = []string{"digest.timezone", "triage.issues_dir", "triage.docs_dir", "triage.vault_dir"}

// Resolve builds the effective settings: environment, then the stored rows,
// then base. base is config.Default normally; a config file that could not
// be imported yet is the base until it is. Its values read as default. Rows
// for keys the registry does not know, for lists, secrets and bootstrap keys
// are ignored. A stored value that fails its checks does not stop the start:
// the key reads as default and carries the error. Stored rows that make the
// loader fail are left out the same way, each with the loader's message. A
// bad environment value, or a config the base and the environment alone fail
// to resolve, is an error that names the key.
//
// A secret key takes its secret from the first of: the registry's fixed
// variable, the stored secret that open reads (open may be nil), the variable
// base names.
func Resolve(base config.Config, getenv func(string) string, rows []store.StoredSetting, open Opener, opts ...Option) (Effective, error) {
	var o resolveOptions
	for _, f := range opts {
		f(&o)
	}
	opened := map[string]openState{}
	rec := recordOpen(open, opened)
	res, err := applyDropping(base, getenv, rec, rows, o.lists, opened)
	if err != nil {
		return Effective{}, err
	}
	cfg, vals, kept, dropped := res.cfg, res.vals, res.rows, res.dropped
	markDropped(vals, dropped)
	e := Effective{Config: cfg, Values: vals, Lists: markDroppedLists(res.view, res.droppedLists), base: base, getenv: getenv, open: open,
		rows: kept, runRows: kept, opened: opened, dropped: dropped, lists: res.lists, droppedLists: res.droppedLists}
	e.running = map[string]any{}
	for _, k := range keys {
		if k.Class == Restart {
			e.running[k.Path] = vals[k.Path].Value
		}
	}
	return e, nil
}

// Reread returns cur with the stored settings and lists read again, for a
// change made by another process. It keeps what the running process was built
// from, so a restart-class key still shows its pending value and the config
// keeps the value in use.
func Reread(cur Effective, rows []store.StoredSetting, lists map[string][]store.ListRow) (Effective, error) {
	return rebuildWith(cur, rows, listSet(lists))
}

// Candidate returns the settings as they would be after saving draft, the
// values of one page. It changes nothing. Keys the environment sets are
// refused with ErrNotEditable. Every key is checked on its own, then
// the whole config goes through the loader's checks, so a draft that breaks a
// rule across keys is refused with the loader's message. A nil value in the
// draft clears that key's stored value, like Clear. Restart-class keys
// show their new value with RestartPending, while Config keeps the value the
// process runs on.
func Candidate(cur Effective, section string, draft map[string]json.RawMessage) (Effective, error) {
	return candidate(cur, section, draft, false)
}

// checkLegacyKeyHost refuses a page save that moves triage.claudeapi.base_url
// to another host. The legacy Claude API target sends its key (the
// environment's or a stored one) to that URL, so a key is not carried to a
// new host: the target editor in ai.targets clears the key on such a change,
// and this old setting has no key of its own to clear or re-enter.
func checkLegacyKeyHost(cur Effective, draft map[string]json.RawMessage) error {
	const name = "triage.claudeapi.base_url"
	raw, ok := draft[name]
	if !ok || raw == nil || string(bytes.TrimSpace(raw)) == "null" {
		return nil
	}
	var next string
	if json.Unmarshal(raw, &next) != nil {
		return nil
	}
	if ai.EndpointOrigin("claudeapi", next) == ai.EndpointOrigin("claudeapi", cur.Config.Triage.ClaudeAPI.BaseURL) {
		return nil
	}
	return fmt.Errorf("%s: the host cannot change here, because the Claude API key would follow it: use a Claude API target in the target editor and enter its key there", name)
}

// candidate is Candidate; with importing, keys the environment sets may be
// saved too (the saved copy stays hidden behind the environment).
func candidate(cur Effective, section string, draft map[string]json.RawMessage, importing bool) (Effective, error) {
	draft = mirrorAlias(cur, draft)
	names := make([]string, 0, len(draft))
	for name := range draft {
		names = append(names, name)
	}
	sort.Strings(names)
	var blocked []string
	for _, name := range names {
		k, ok := Lookup(name)
		if !ok {
			return Effective{}, fmt.Errorf("%s: unknown setting", name)
		}
		if k.Section != section {
			return Effective{}, fmt.Errorf("%s: belongs to section %q, not %q", name, k.Section, section)
		}
		switch k.Type {
		case "list", "map", "secret":
			return Effective{}, fmt.Errorf("%s: a %s setting is not saved through a page", name, k.Type)
		}
		if draft[name] == nil {
			// A nil value clears the stored value; clearing a row the
			// environment hides is allowed.
			continue
		}
		if k.Class == Bootstrap {
			blocked = append(blocked, name)
			continue
		}
		if cur.Values[name].Source == "env" && !importing {
			blocked = append(blocked, name)
		}
	}
	if len(blocked) > 0 {
		return Effective{}, ErrNotEditable{Keys: blocked}
	}
	if err := checkLegacyKeyHost(cur, draft); err != nil {
		return Effective{}, err
	}
	for _, name := range names {
		if draft[name] == nil {
			continue
		}
		k, _ := Lookup(name)
		v, err := parseJSON(k, draft[name])
		if err == nil {
			err = checkSaved(k, v)
		}
		if err != nil {
			return Effective{}, err
		}
	}

	now := time.Now().UTC()
	rows := withoutRows(cur.rows, names)
	for _, name := range names {
		if draft[name] == nil {
			continue
		}
		rows = append(rows, store.StoredSetting{Key: name, Value: draft[name], UpdatedAt: now})
	}

	next, err := rebuild(cur.forget(names), rows)
	if err != nil {
		return Effective{}, err
	}
	// A value the loader would not use (a zero it treats as unset) is not
	// saved.
	for _, name := range names {
		if draft[name] != nil && next.Values[name].Error != "" {
			return Effective{}, errors.New(next.Values[name].Error)
		}
	}
	return next, nil
}

// forget returns cur without the dropped-row marks of the given keys, which
// are being saved or cleared.
func (cur Effective) forget(names []string) Effective {
	if len(cur.dropped) == 0 {
		return cur
	}
	d := maps.Clone(cur.dropped)
	for _, n := range names {
		delete(d, n)
	}
	cur.dropped = d
	return cur
}

// rebuild resolves cur's inputs again with rows as the stored values, keeping
// the values of restart keys the running config was built from.
func rebuild(cur Effective, rows []store.StoredSetting) (Effective, error) {
	return rebuildWith(cur, rows, cur.lists)
}

// rebuildWith is rebuild with lists as the saved list items.
func rebuildWith(cur Effective, rows []store.StoredSetting, lists listSet) (Effective, error) {
	next := Effective{base: cur.base, getenv: cur.getenv, open: cur.open, rows: rows, runRows: cur.runRows,
		running: cur.running, opened: cur.opened, dropped: cur.dropped, lists: lists, droppedLists: cur.droppedLists}
	// Values and validation use the new rows and the secrets as stored now.
	// The config the services read keeps the running value of every
	// restart-class key, secrets included.
	live, vals, view, err := apply(cur.base, cur.getenv, cur.open, rows, lists)
	if err != nil {
		return Effective{}, err
	}
	frozen := make([]store.StoredSetting, 0, len(rows))
	for _, r := range rows {
		if k, ok := Lookup(r.Key); !ok || k.Class != Restart {
			frozen = append(frozen, r)
		}
	}
	for _, r := range cur.runRows {
		if k, ok := Lookup(r.Key); ok && k.Class == Restart {
			frozen = append(frozen, r)
		}
	}
	cfg, _, _, err := apply(cur.base, cur.getenv, cur.frozenOpen(), frozen, lists)
	if err != nil {
		return Effective{}, err
	}
	for _, k := range keys {
		if k.Class != Restart {
			continue
		}
		r := vals[k.Path]
		if plain, ok := restartSecrets[k.Path]; ok {
			// Pending when a restart would read another secret than the
			// one the process runs on.
			r.RestartPending = plain(live) != plain(cur.Config)
		} else {
			r.RestartPending = !reflect.DeepEqual(r.Value, cur.running[k.Path])
		}
		vals[k.Path] = r
	}
	markDropped(vals, cur.dropped)
	next.Config, next.Values = cfg, vals
	next.Lists = markDroppedLists(view, next.droppedLists)
	return next, nil
}

// DBKeys lists, in order, the keys whose effective value comes from the
// database, for the line logged at start.
func (e Effective) DBKeys() []string {
	var out []string
	for path, r := range e.Values {
		if r.Source == "db" {
			out = append(out, path)
		}
	}
	sort.Strings(out)
	return out
}

// BadRows lists, in order, the keys whose stored or environment value was not
// used; Values[key].Error says why.
func (e Effective) BadRows() []string {
	var out []string
	for path, r := range e.Values {
		if r.Error != "" {
			out = append(out, path)
		}
	}
	sort.Strings(out)
	return out
}

// apply builds the config and the per-key values from base, environment and
// rows.
func apply(base config.Config, getenv func(string) string, open Opener, rows []store.StoredSetting, lists listSet) (config.Config, map[string]Resolved, map[string][]ListItem, error) {
	stored := map[string]store.StoredSetting{}
	for _, r := range rows {
		stored[r.Key] = r
	}
	cfg := base.Clone()
	vals := make(map[string]Resolved, len(keys))
	held := map[string]any{}            // values of keys the config has no field for
	zeros := map[string]string{}        // zero values to compare with what the loader kept
	storedSecret := map[string]string{} // plain values the loader reads under a stand-in name
	standIn := map[string]bool{}
	for _, k := range keys {
		r := Resolved{}
		row, hasRow := stored[k.Path]
		if k.Type == "list" || k.Type == "map" {
			r.Source = "default"
			if len(lists[k.Path]) > 0 {
				r.Source = "db"
			}
			vals[k.Path] = r
			continue
		}
		r.EnvName = EnvName(k)
		envVal := getenv(r.EnvName)
		if k.Secret {
			secretSource(&cfg, k, &r, envVal, open, storedSecret, standIn)
			vals[k.Path] = r
			continue
		}
		set := func(v any) error {
			if hasField(k.Path) {
				return writeValue(&cfg, k, v)
			}
			held[k.Path] = v
			return nil
		}
		zero := func(v any) {
			switch x := v.(type) {
			case int:
				if x == 0 {
					zeros[k.Path] = "0"
				}
			case float64:
				if x == 0 {
					zeros[k.Path] = "0"
				}
			case time.Duration:
				if x == 0 {
					zeros[k.Path] = "0s"
				}
			}
		}
		switch {
		case envVal != "":
			v, err := parseEnv(k, envVal)
			if err != nil {
				return config.Config{}, nil, nil, fmt.Errorf("%s (%s): %w", r.EnvName, k.Path, err)
			}
			if err := set(v); err != nil {
				return config.Config{}, nil, nil, err
			}
			zero(v)
			r.Source = "env"
		case hasRow && k.Class != Bootstrap:
			r.Source = "default"
			v, err := parseJSON(k, row.Value)
			if err == nil {
				err = set(v)
			}
			if err != nil {
				// A bad stored row must not stop the start.
				r.Error = err.Error()
				break
			}
			zero(v)
			r.Source = "db"
			if !row.UpdatedAt.IsZero() {
				r.UpdatedAt = row.UpdatedAt.UTC().Format(time.RFC3339)
			}
			r.UpdatedBy = row.UpdatedBy
		default:
			r.Source = "default"
		}
		r.Overridden = hasRow && r.Source != "db" && r.Error == "" && k.Type != "list"
		vals[k.Path] = r
	}
	// Values the loader took from other keys are taken again when the key
	// they follow changed. A value a base config file sets itself (one that
	// is not what the defaults derive) stays.
	def := config.Default()
	for _, p := range derived {
		if vals[p].Source != "default" {
			continue
		}
		k, _ := Lookup(p)
		bv, _ := readValue(&base, k)
		dv, _ := readValue(&def, k)
		if bv != nil && bv != "" && bv != dv {
			continue
		}
		if err := writeValue(&cfg, k, ""); err != nil {
			return config.Config{}, nil, nil, err
		}
	}
	// With no mode in the environment or the database, config.Default keeps
	// the mode none it was given. A base read from a config file that names
	// no mode starts in oidc when it has an auth.oidc block, else in local.
	if vals["auth.mode"].Source == "default" && cfg.Auth.Mode == "" {
		cfg.Auth.Mode = "local"
		if base.Auth.OIDC != nil {
			cfg.Auth.Mode = "oidc"
		}
	}
	// The saved list items join the base's before the loader reads the
	// config; the secrets their references name are read the same way.
	env := newRowEnv(open, getenv, cfg.Integrations.SecretsDir, storedSecret)
	view, err := applyLists(&cfg, lists, env)
	if err != nil {
		return config.Config{}, nil, nil, err
	}
	aliasTriageLimits(&cfg, vals)
	nBaseTargets := len(base.AI.Targets)
	read := func(name string) string {
		if v, ok := storedSecret[name]; ok {
			return v
		}
		return getenv(name)
	}
	if err := cfg.Resolve(read); err != nil {
		return config.Config{}, nil, nil, env.rewrite(hideStandIns(err, standIn))
	}
	mergeLegacyTargets(&cfg, nBaseTargets, view)
	if err := checkSavedChannels(cfg, view); err != nil {
		return config.Config{}, nil, nil, err
	}
	for _, k := range keys {
		if k.Type == "list" || k.Type == "map" {
			continue
		}
		r := vals[k.Path]
		if hv, ok := held[k.Path]; ok {
			r.Value = display(hv)
		} else if v, ok := readValue(&cfg, k); ok {
			r.Value = display(v)
		} else if k.Default != nil {
			r.Value = k.Default
		}
		if standIn[k.Path] {
			r.Value = ""
		}
		// A zero the loader treats as unset becomes the default: say so.
		if z, ok := zeros[k.Path]; ok {
			if v, ok := readValue(&cfg, k); ok && !isZero(v) {
				r.Error = fmt.Sprintf("%s: %s is treated as unset; the default applies", k.Path, z)
				if r.Source != "env" {
					// The environment still sets the key, so the page
					// must not offer it; a stored zero is not used.
					r.Source, r.UpdatedAt, r.UpdatedBy, r.Overridden = "default", "", "", false
				}
			}
		}
		vals[k.Path] = r
	}
	return cfg, vals, view, nil
}

func isZero(v any) bool {
	switch x := v.(type) {
	case int:
		return x == 0
	case float64:
		return x == 0
	case time.Duration:
		return x == 0
	}
	return false
}

// secretSource decides where a secret key's secret comes from and makes the
// config read it from there: the registry's fixed variable, else the stored
// secret, else the variable the base names. The key's field in the config
// holds the name of the variable the loader reads.
func secretSource(cfg *config.Config, k Key, r *Resolved, fixed string, open Opener, storedSecret map[string]string, standIn map[string]bool) {
	r.Source = "default"
	if k.Class == Bootstrap {
		// A bootstrap secret comes from the environment only.
		open = nil
	}
	switch {
	case fixed != "":
		if secretFieldUsable(cfg, k) {
			writeValue(cfg, k, r.EnvName)
		}
		r.Source = "env"
	case open != nil:
		plain, found, err := open(k.Path)
		switch {
		case !found && err == nil:
		case err != nil:
			r.Unreadable = true
		default:
			name := secretPrefix + k.Path
			if secretFieldUsable(cfg, k) {
				writeValue(cfg, k, name)
				storedSecret[name] = plain
				standIn[k.Path] = true
			}
			r.Source = "db"
		}
	}
	if r.Source == "default" && r.Unreadable {
		// A stored secret that cannot be opened is still where the key comes from.
		r.Source = "db"
	}
}

// secretFieldUsable reports whether the loader can be pointed at another
// variable for k without switching on something the settings left off: the
// section must exist already, and the OpenObserve token is not set next to a
// user and password.
func secretFieldUsable(cfg *config.Config, k Key) bool {
	if _, ok := readValue(cfg, k); !ok {
		return false
	}
	if k.Path == "history.openobserve.token_env" {
		o := cfg.History.OpenObserve
		return o.User == "" && o.PasswordEnv == ""
	}
	if k.Path == "history.openobserve.password_env" {
		return cfg.History.OpenObserve.TokenEnv == ""
	}
	return true
}

// hideStandIns replaces the names stored secrets are read under in a loader
// message with the key the secret belongs to.
func hideStandIns(err error, standIn map[string]bool) error {
	msg := err.Error()
	if !strings.Contains(msg, secretPrefix) {
		return err
	}
	for path := range standIn {
		name := secretPrefix + path
		msg = strings.ReplaceAll(msg, "environment variable "+name, "stored secret "+path)
		msg = strings.ReplaceAll(msg, name, "stored secret "+path)
	}
	return errors.New(msg)
}

// applied is what applyDropping builds.
type applied struct {
	cfg          config.Config
	vals         map[string]Resolved
	view         map[string][]ListItem
	rows         []store.StoredSetting // stored values kept
	dropped      map[string]droppedRow
	lists        listSet // saved list items kept
	droppedLists map[string]droppedList
}

// applyDropping is apply that leaves out stored rows the loader refuses. When
// the loader fails with every row, the saved list items are admitted first,
// one at a time on top of the base and the environment (kept when the config
// still resolves, dropped with that run's message otherwise); then the stored
// setting rows are admitted: first the rows that take no part in the config
// (they cannot fail it; if the config fails with them alone, the base or the
// environment is at fault and that error is returned), then each used row in
// key order, kept when the config still resolves and dropped with that run's
// message otherwise. A second pass tries the dropped rows again, so a row
// that needs a later one comes back, and the dropped list items against the
// settings that were kept. A message caused by a stored secret that cannot be
// opened says so.
func applyDropping(base config.Config, getenv func(string) string, open Opener, rows []store.StoredSetting, lists listSet, opened map[string]openState) (applied, error) {
	cfg, vals, view, err := apply(base, getenv, open, rows, lists)
	if err == nil {
		return applied{cfg: cfg, vals: vals, view: view, rows: rows, lists: lists}, nil
	}
	res := applied{}
	keptLists, droppedLists := listSet{}, map[string]droppedList{}
	// run applies kept rows and kept list items, with the note on unreadable
	// stored secrets added to a failure.
	run := func(rs []store.StoredSetting, ls listSet) error {
		c, v, w, e := apply(base, getenv, open, rs, ls)
		if e != nil {
			return withSecretNote(e, opened, func(o Opener) error {
				_, _, _, e := apply(base, getenv, o, rs, ls)
				return e
			}, open)
		}
		res.cfg, res.vals, res.view = c, v, w
		return nil
	}
	var used, kept []store.StoredSetting
	for _, r := range rows {
		if usedRow(r, getenv) {
			used = append(used, r)
		} else {
			kept = append(kept, r)
		}
	}
	// The saved list items first, against the rows that take no part.
	if e := run(kept, listSet{}); e != nil {
		return applied{}, e
	}
	if len(used) == 0 && len(lists) == 0 {
		// Nothing was left out and the same inputs read fine this time: the
		// first failure stands.
		return applied{}, err
	}
	admit := func(row store.ListRow, path string, base []store.StoredSetting) bool {
		next := maps.Clone(keptLists)
		next[path] = append(slices.Clone(next[path]), row)
		if e := run(base, next); e != nil {
			droppedLists[listLabel(path, row.ID)] = droppedList{row: row, msg: e.Error()}
			return false
		}
		keptLists = next
		delete(droppedLists, listLabel(path, row.ID))
		return true
	}
	var waitingLists []store.ListRow
	var waitingPaths []string
	for _, p := range ListPaths() {
		for _, row := range lists[p] {
			if !admit(row, p, kept) {
				waitingLists = append(waitingLists, row)
				waitingPaths = append(waitingPaths, p)
			}
		}
	}
	retryLists := func(base []store.StoredSetting) {
		for i, row := range waitingLists {
			if _, still := droppedLists[listLabel(waitingPaths[i], row.ID)]; still {
				admit(row, waitingPaths[i], base)
			}
		}
	}
	finish := func(keptRows []store.StoredSetting, droppedRows map[string]droppedRow) (applied, error) {
		retryLists(keptRows)
		if err := run(keptRows, keptLists); err != nil {
			return applied{}, err
		}
		res.rows, res.dropped, res.lists, res.droppedLists = keptRows, droppedRows, keptLists, droppedLists
		return res, nil
	}
	if len(used) == 0 {
		return finish(kept, nil)
	}
	try := func(rs []store.StoredSetting) error { return run(rs, keptLists) }
	if err := try(kept); err != nil {
		return applied{}, err
	}
	sort.SliceStable(used, func(a, b int) bool { return used[a].Key < used[b].Key })
	dropped := map[string]droppedRow{}
	var waiting []store.StoredSetting
	for _, r := range used {
		if e := try(append(slices.Clone(kept), r)); e != nil {
			dropped[r.Key] = droppedRow{row: r, msg: e.Error()}
			waiting = append(waiting, r)
			continue
		}
		kept = append(kept, r)
	}
	for _, r := range waiting {
		if e := try(append(slices.Clone(kept), r)); e != nil {
			dropped[r.Key] = droppedRow{row: r, msg: e.Error()}
			continue
		}
		kept = append(kept, r)
		delete(dropped, r.Key)
	}
	// The last run may have failed: build the result from what was kept.
	return finish(kept, dropped)
}

// withSecretNote adds to a loader error the stored secrets that could not be
// opened and caused it: a secret is named when the error changes once it reads
// as present. run applies the same inputs with another opener.
func withSecretNote(err error, opened map[string]openState, run func(Opener) error, open Opener) error {
	if open == nil {
		return err
	}
	names := make([]string, 0, len(opened))
	for name, st := range opened {
		if st.err != nil {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var notes []string
	for _, name := range names {
		k, ok := Lookup(name)
		if !ok {
			continue
		}
		present := func(n string) (string, bool, error) {
			if n == name {
				return placeholderSecret, true, nil
			}
			return open(n)
		}
		if e := run(present); e != nil && e.Error() == err.Error() {
			continue
		}
		notes = append(notes, unreadableNote(k, opened[name].err))
	}
	if len(notes) == 0 {
		return err
	}
	return fmt.Errorf("%w; %s", err, strings.Join(notes, "; "))
}

// placeholderSecret stands for a secret that cannot be opened when checking
// whether it is what fails the loader; it passes every length and form check.
var placeholderSecret = "$2" + strings.Repeat("x", 62)

// unreadableNote says why the stored secret of k cannot be read and how to
// start, without the underlying error.
func unreadableNote(k Key, err error) string {
	way := fmt.Sprintf("set %s", EnvName(k))
	switch {
	case errors.Is(err, sealing.ErrWrongKey):
		return fmt.Sprintf("stored secret %s cannot be read: it was stored with another %s. Start with the old key, or %s", k.Path, sealing.KeyEnv, way)
	case errors.Is(err, sealing.ErrNoKey):
		return fmt.Sprintf("stored secret %s cannot be read: %s is not set or not usable. Set it, or %s", k.Path, sealing.KeyEnv, way)
	case errors.Is(err, sealing.ErrCorrupt):
		return fmt.Sprintf("stored secret %s cannot be read: it is damaged. Set %s, or enter it again", k.Path, EnvName(k))
	}
	return fmt.Sprintf("stored secret %s cannot be read. Set %s", k.Path, EnvName(k))
}

// usedRow reports whether a stored row takes part in the config: a known key
// the page saves that the environment does not set.
func usedRow(r store.StoredSetting, getenv func(string) string) bool {
	k, ok := Lookup(r.Key)
	if !ok || k.Secret || k.Class == Bootstrap || k.Type == "list" || k.Type == "map" {
		return false
	}
	return getenv(EnvName(k)) == ""
}

// markDropped records on each dropped key why its stored value is not used.
func markDropped(vals map[string]Resolved, dropped map[string]droppedRow) {
	for path, d := range dropped {
		r := vals[path]
		r.Error = d.msg
		r.Overridden = false
		vals[path] = r
	}
}

// restartSecrets reads, for each restart-class secret key, the secret the
// config holds.
var restartSecrets = map[string]func(config.Config) string{
	"mqtt.password_env": func(c config.Config) string { return c.MQTT.Password },
}

// recordOpen wraps open so that what it returns for each secret key is noted
// in opened (found and error only).
func recordOpen(open Opener, opened map[string]openState) Opener {
	if open == nil {
		return nil
	}
	return func(name string) (string, bool, error) {
		plain, found, err := open(name)
		opened[name] = openState{found: found, err: err}
		return plain, found, err
	}
}

// frozenOpen is the opener the running config is rebuilt with: restart-class
// secret keys get what they had at the start, taken from the running config;
// every other secret is read as stored now.
func (cur Effective) frozenOpen() Opener {
	if cur.open == nil {
		return nil
	}
	return func(name string) (string, bool, error) {
		plain, ok := restartSecrets[name]
		if !ok {
			return cur.open(name)
		}
		st := cur.opened[name]
		switch {
		case !st.found:
			return "", false, nil
		case st.err != nil:
			return "", true, st.err
		}
		return plain(cur.Config), true, nil
	}
}
