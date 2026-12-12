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
	rows    []store.StoredSetting // stored values now
	runRows []store.StoredSetting // stored values the running config was built from
	running map[string]any        // restart-class values at the start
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
// its checks, or a config that fails to resolve, is an error that names the key.
func Resolve(file config.Config, src config.Sources, getenv func(string) string, rows []store.StoredSetting) (Effective, error) {
	e := Effective{file: file, src: src, getenv: getenv, rows: rows, runRows: rows}
	cfg, vals, err := apply(file, src, getenv, rows)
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
// rule across keys is refused with the loader's message. Restart-class keys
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
		k, _ := Lookup(name)
		if _, err := parseJSON(k, draft[name]); err != nil {
			return Effective{}, err
		}
	}

	now := time.Now().UTC()
	rows := make([]store.StoredSetting, 0, len(cur.rows)+len(draft))
	for _, r := range cur.rows {
		if _, ok := draft[r.Key]; !ok {
			rows = append(rows, r)
		}
	}
	for _, name := range names {
		rows = append(rows, store.StoredSetting{Key: name, Value: draft[name], UpdatedAt: now})
	}

	return rebuild(cur, rows)
}

// rebuild resolves cur's inputs again with rows as the stored values, keeping
// the values of restart keys the running config was built from.
func rebuild(cur Effective, rows []store.StoredSetting) (Effective, error) {
	next := Effective{file: cur.file, src: cur.src, getenv: cur.getenv, rows: rows, runRows: cur.runRows, running: cur.running}
	// Values and validation use the new rows. The config the services read
	// keeps the running value of every restart-class key.
	_, vals, err := apply(cur.file, cur.src, cur.getenv, rows)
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
	cfg, _, err := apply(cur.file, cur.src, cur.getenv, frozen)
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

// apply builds the config and the per-key values from file, environment and
// rows.
func apply(file config.Config, src config.Sources, getenv func(string) string, rows []store.StoredSetting) (config.Config, map[string]Resolved, error) {
	stored := map[string]store.StoredSetting{}
	for _, r := range rows {
		stored[r.Key] = r
	}
	cfg := file.Clone()
	vals := make(map[string]Resolved, len(keys))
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
		switch {
		case k.Secret:
			// The value is a variable name; the secret itself resolves in
			// the loader, from the variable the file names or the fixed one.
			r.Source = "default"
			if src.InFile(k.Path) {
				r.Source, r.FilePath = "file", k.Path
			} else if envVal != "" {
				r.Source = "env"
			}
		case envVal != "":
			v, err := parseEnv(k, envVal)
			if err != nil {
				return config.Config{}, nil, fmt.Errorf("%s (%s): %w", r.EnvName, k.Path, err)
			}
			if err := writeValue(&cfg, k, v); err != nil {
				return config.Config{}, nil, err
			}
			r.Source = "env"
		case src.InFile(k.Path):
			r.Source, r.FilePath = "file", k.Path
		case hasRow && k.Class != Bootstrap:
			v, err := parseJSON(k, row.Value)
			if err != nil {
				return config.Config{}, nil, fmt.Errorf("stored setting %w", err)
			}
			if err := writeValue(&cfg, k, v); err != nil {
				return config.Config{}, nil, err
			}
			r.Source = "db"
			if !row.UpdatedAt.IsZero() {
				r.UpdatedAt = row.UpdatedAt.UTC().Format(time.RFC3339)
			}
			r.UpdatedBy = row.UpdatedBy
		default:
			r.Source = "default"
		}
		r.Overridden = hasRow && r.Source != "db" && !k.Secret && k.Type != "list"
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
	if err := cfg.Resolve(getenv); err != nil {
		return config.Config{}, nil, err
	}
	for _, k := range keys {
		if k.Type == "list" || k.Type == "map" {
			continue
		}
		r := vals[k.Path]
		if v, ok := readValue(&cfg, k); ok {
			r.Value = display(v)
		} else if k.Default != nil {
			r.Value = k.Default
		}
		vals[k.Path] = r
	}
	return cfg, vals, nil
}
