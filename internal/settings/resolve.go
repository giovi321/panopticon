package settings

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/store"
)

// Resolved is the effective value of one key and where it came from.
type Resolved struct {
	// Value is nil for list keys, which live in their own rows. A secret key
	// holds the name of the variable, never the secret. Durations are text.
	Value any
	// Source is env, file, db or default.
	Source string
	// EnvName is the variable that sets the key; empty for lists.
	EnvName string
	// FilePath is the key's path in the config file when the file sets it.
	FilePath             string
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
	// Overridden is set when a stored value exists that the file or the
	// environment hides.
	Overridden bool
}

// Effective is the config the services run on plus the source of every key.
type Effective struct {
	Config config.Config
	Values map[string]Resolved

	file    config.Config
	src     config.Sources
	getenv  func(string) string
	open    Opener
	rows    []store.StoredSetting // stored values now
	runRows []store.StoredSetting // stored values the running config was built from
	running map[string]any        // restart-class values at the start
	// secretPending names restart-class secret keys whose stored secret
	// changed after the start.
	secretPending map[string]bool
}

// ErrNotEditable is returned for a draft that names keys the page cannot
// change: set in the config file or the environment, or bootstrap keys.
type ErrNotEditable struct{ Keys []string }

func (e ErrNotEditable) Error() string {
	return "not editable here (set in the config file or the environment): " + strings.Join(e.Keys, ", ")
}

// derived are keys whose default is taken from another key at load time. A
// value the loader derived from the file's other keys must be derived again
// when a stored value changes those.
var derived = []string{"digest.timezone", "triage.issues_dir", "triage.docs_dir", "triage.vault_dir"}

// Resolve builds the effective settings: environment, then the config file,
// then the stored rows, then the defaults. file is the loaded config, src
// says which keys the file sets. Rows for keys the registry does not know, for
// lists, secrets and bootstrap keys are ignored. A stored value that fails
// its checks does not stop the start: the key reads as default and carries
// the error. A bad environment value, or a config that fails to resolve, is
// an error that names the key.
//
// A secret key takes its secret from the first of: the variable the file
// names, the registry's fixed variable, the stored secret that open reads
// (open may be nil).
func Resolve(file config.Config, src config.Sources, getenv func(string) string, rows []store.StoredSetting, open Opener) (Effective, error) {
	e := Effective{file: file, src: src, getenv: getenv, open: open, rows: rows, runRows: rows}
	cfg, vals, err := apply(file, src, getenv, open, rows)
	if err != nil {
		return Effective{}, err
	}
	e.Config, e.Values = cfg, vals
	e.running = map[string]any{}
	for _, k := range keys {
		if k.Class == Restart {
			e.running[k.Path] = vals[k.Path].Value
		}
	}
	return e, nil
}

// Candidate returns the settings as they would be after saving draft, the
// values of one page. It changes nothing. Keys the file or the environment
// set are refused with ErrNotEditable. Every key is checked on its own, then
// the whole config goes through the loader's checks, so a draft that breaks a
// rule across keys is refused with the loader's message. A nil value in the
// draft clears that key's stored value, like Clear. Restart-class keys
// show their new value with RestartPending, while Config keeps the value the
// process runs on.
func Candidate(cur Effective, section string, draft map[string]json.RawMessage) (Effective, error) {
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
			// A nil value clears the stored value; clearing a row the file
			// or the environment hides is allowed.
			continue
		}
		if k.Class == Bootstrap {
			blocked = append(blocked, name)
			continue
		}
		if s := cur.Values[name].Source; s == "env" || s == "file" {
			blocked = append(blocked, name)
		}
	}
	if len(blocked) > 0 {
		return Effective{}, ErrNotEditable{Keys: blocked}
	}
	for _, name := range names {
		if draft[name] == nil {
			continue
		}
		k, _ := Lookup(name)
		if _, err := parseJSON(k, draft[name]); err != nil {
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

	return rebuild(cur, rows)
}

// rebuild resolves cur's inputs again with rows as the stored values, keeping
// the values of restart keys the running config was built from.
func rebuild(cur Effective, rows []store.StoredSetting) (Effective, error) {
	next := Effective{file: cur.file, src: cur.src, getenv: cur.getenv, open: cur.open, rows: rows, runRows: cur.runRows, running: cur.running, secretPending: cur.secretPending}
	// Values and validation use the new rows. The config the services read
	// keeps the running value of every restart-class key.
	_, vals, err := apply(cur.file, cur.src, cur.getenv, cur.open, rows)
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
	cfg, _, err := apply(cur.file, cur.src, cur.getenv, cur.open, frozen)
	if err != nil {
		return Effective{}, err
	}
	for _, k := range keys {
		if k.Class == Restart {
			r := vals[k.Path]
			r.RestartPending = !reflect.DeepEqual(r.Value, cur.running[k.Path])
			vals[k.Path] = r
		}
	}
	for path := range cur.secretPending {
		r := vals[path]
		r.RestartPending = true
		vals[path] = r
	}
	next.Config, next.Values = cfg, vals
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

// apply builds the config and the per-key values from file, environment and
// rows.
func apply(file config.Config, src config.Sources, getenv func(string) string, open Opener, rows []store.StoredSetting) (config.Config, map[string]Resolved, error) {
	stored := map[string]store.StoredSetting{}
	for _, r := range rows {
		stored[r.Key] = r
	}
	cfg := file.Clone()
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
			if src.InFile(k.Path) {
				r.Source, r.FilePath = "file", k.Path
			}
			vals[k.Path] = r
			continue
		}
		r.EnvName = EnvName(k)
		envVal := getenv(r.EnvName)
		if k.Secret {
			secretSource(&cfg, k, &r, src, getenv, envVal, open, storedSecret, standIn)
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
				return config.Config{}, nil, fmt.Errorf("%s (%s): %w", r.EnvName, k.Path, err)
			}
			if err := set(v); err != nil {
				return config.Config{}, nil, err
			}
			zero(v)
			r.Source = "env"
		case src.InFile(k.Path):
			r.Source, r.FilePath = "file", k.Path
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
	// they follow changed.
	for _, p := range derived {
		if vals[p].Source != "default" {
			continue
		}
		k, _ := Lookup(p)
		if err := writeValue(&cfg, k, ""); err != nil {
			return config.Config{}, nil, err
		}
	}
	read := func(name string) string {
		if v, ok := storedSecret[name]; ok {
			return v
		}
		return getenv(name)
	}
	if err := cfg.Resolve(read); err != nil {
		return config.Config{}, nil, err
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
				r.Source, r.UpdatedAt, r.UpdatedBy, r.Overridden = "default", "", "", false
			}
		}
		vals[k.Path] = r
	}
	return cfg, vals, nil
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
// config read it from there: the variable the file names, else the registry's
// fixed variable, else the stored secret. The key's field in the config holds
// the name of the variable the loader reads.
func secretSource(cfg *config.Config, k Key, r *Resolved, src config.Sources, getenv func(string) string, fixed string, open Opener, storedSecret map[string]string, standIn map[string]bool) {
	r.Source = "default"
	fileVar := ""
	if src.InFile(k.Path) {
		r.Source, r.FilePath = "file", k.Path
		if v, ok := readValue(cfg, k); ok {
			fileVar, _ = v.(string)
		}
	}
	switch {
	case fileVar != "" && getenv(fileVar) != "":
	case fixed != "":
		if secretFieldUsable(cfg, k) {
			writeValue(cfg, k, r.EnvName)
		}
		if r.Source == "default" {
			r.Source = "env"
		}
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
			if r.Source == "default" {
				r.Source = "db"
			}
		}
	}
	if r.Source == "default" && r.Unreadable {
		// A stored secret that cannot be opened is still where the key comes from.
		r.Source = "db"
	}
}

// secretFieldUsable reports whether the loader can be pointed at another
// variable for k without switching on something the file left off: the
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
