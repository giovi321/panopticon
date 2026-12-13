// Package openobserve is the integration type "openobserve": an OpenObserve
// server whose PromQL endpoint serves the history of items that a map of
// key globs to queries covers. It reports no objects; its health is a cheap
// query once per interval.
package openobserve

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/integrations"
)

// ID is the type id.
const ID = "openobserve"

// Config keys.
const (
	FURL      = "url"
	FOrg      = "org"
	FStream   = "stream"
	FUser     = "user"
	FPassword = "password"
	FToken    = "token"
	FStep     = "step"
	FTimeout  = "timeout"
	FMap      = "map"
)

// Keys of one map entry.
const (
	MapKey   = "key"
	MapQuery = "query"
)

// Defaults of the fields.
const (
	DefaultOrg      = "default"
	DefaultStep     = "1m"
	DefaultTimeout  = "15s"
	DefaultInterval = 5 * time.Minute
)

// Widget is the UI control that edits the map field.
const Widget = "openobserve-map"

type o2Type struct{}

func init() { integrations.Register(o2Type{}) }

func (o2Type) Manifest() integrations.Manifest {
	return integrations.Manifest{
		ID:            ID,
		Name:          "OpenObserve",
		Description:   "An OpenObserve server that answers PromQL: the history of the items a key map covers",
		Version:       "1.0",
		Docs:          "integrations/openobserve/",
		Mode:          integrations.ModePoll,
		Capabilities:  []string{integrations.CapHistory},
		KeyPrefix:     "openobserve",
		SchemaVersion: 1,
		Interval:      DefaultInterval,
		Icon:          "chart-line",
		NoObjects:     true,
	}
}

func (o2Type) Schema() integrations.Schema {
	return integrations.Schema{URLField: FURL, Fields: []integrations.Field{
		{Key: FURL, Label: "Address", Type: integrations.FieldURL, Required: true, Placeholder: "http://host1:5080",
			Help: "http(s)://host:port of OpenObserve, as Panopticon reaches it"},
		{Key: FOrg, Label: "Organization", Type: integrations.FieldString, Default: DefaultOrg},
		{Key: FStream, Label: "Stream", Type: integrations.FieldString, Default: "",
			Help: "Fills {stream} in the queries"},
		{Key: FUser, Label: "User name", Type: integrations.FieldString, Default: "", Group: "Login",
			Help: "With the password; or use a token instead"},
		{Key: FPassword, Label: "Password", Type: integrations.FieldSecret, Default: "", Group: "Login"},
		{Key: FToken, Label: "Token", Type: integrations.FieldSecret, Default: "", Group: "Login",
			Help: "The value after \"Basic \" that OpenObserve shows for an API client. Set either the token, or user name and password"},
		{Key: FStep, Label: "Step", Type: integrations.FieldDuration, Default: DefaultStep, Advanced: true,
			Help: "Resolution of a range query, at least 1s; it grows for long spans"},
		{Key: FTimeout, Label: "Timeout", Type: integrations.FieldDuration, Default: DefaultTimeout, Advanced: true,
			Help: "At least 1s"},
		{Key: FMap, Label: "Key map", Type: integrations.FieldObject, Required: true, Group: "Queries", Widget: Widget,
			Help: `Entries of {"key": "<glob over the item key>", "query": "<PromQL>"}, first match wins. In a query, {node}, {key}, {match} (what the first * matched) and {stream} are replaced`},
	}}
}

// ParseMap reads the key map of a config: a list of {key, query} objects.
// Errors name the entry, like config.map[2].query: is required.
func ParseMap(cfg integrations.Config) ([]history.O2Map, error) {
	var rows []map[string]any
	switch v := cfg[FMap].(type) {
	case nil:
	case []any:
		for i, e := range v {
			m, ok := e.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("config.%s[%d]: must be an object with key and query", FMap, i)
			}
			rows = append(rows, m)
		}
	case []map[string]any:
		rows = v
	case []map[string]string:
		for _, e := range v {
			m := map[string]any{}
			for k, s := range e {
				m[k] = s
			}
			rows = append(rows, m)
		}
	case []history.O2Map:
		out := make([]history.O2Map, len(v))
		copy(out, v)
		rows = nil
		for _, e := range out {
			rows = append(rows, map[string]any{MapKey: e.Key, MapQuery: e.Query})
		}
	default:
		return nil, fmt.Errorf("config.%s: must be a list of entries with key and query", FMap)
	}
	var errs []error
	out := make([]history.O2Map, 0, len(rows))
	for i, m := range rows {
		for k := range m {
			if k != MapKey && k != MapQuery {
				errs = append(errs, fmt.Errorf("config.%s[%d].%s: not a field of a map entry", FMap, i, k))
			}
		}
		key, _ := m[MapKey].(string)
		q, _ := m[MapQuery].(string)
		if strings.TrimSpace(key) == "" {
			errs = append(errs, fmt.Errorf("config.%s[%d].%s: is required", FMap, i, MapKey))
		}
		if strings.TrimSpace(q) == "" {
			errs = append(errs, fmt.Errorf("config.%s[%d].%s: is required", FMap, i, MapQuery))
		}
		out = append(out, history.O2Map{Key: key, Query: q})
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return out, nil
}

// MapConfig is the config value of a key map, for code that builds a
// config (a migration).
func MapConfig(entries []history.O2Map) []any {
	out := make([]any, len(entries))
	for i, e := range entries {
		out[i] = map[string]any{MapKey: e.Key, MapQuery: e.Query}
	}
	return out
}

func (o2Type) Validate(cfg integrations.Config) error {
	var errs []error
	tok := cfg.String(FToken) != ""
	user, pass := cfg.String(FUser) != "", cfg.String(FPassword) != ""
	switch {
	case tok && (user || pass):
		errs = append(errs, fmt.Errorf("config.%s: set either a token, or a user name and password, not both", FToken))
	case !tok && !user && !pass:
		errs = append(errs, fmt.Errorf("config.%s: set a token, or a user name and password", FToken))
	case !tok && user && !pass:
		errs = append(errs, fmt.Errorf("config.%s: a user name needs a password", FPassword))
	case !tok && pass && !user:
		errs = append(errs, fmt.Errorf("config.%s: a password needs a user name", FUser))
	}
	for _, k := range []string{FStep, FTimeout} {
		if s := cfg.String(k); s != "" && cfg.Duration(k, 0) < time.Second {
			errs = append(errs, fmt.Errorf("config.%s: at least 1s", k))
		}
	}
	if m, err := ParseMap(cfg); err != nil {
		errs = append(errs, err)
	} else if len(m) == 0 {
		errs = append(errs, fmt.Errorf("config.%s: at least one entry is required", FMap))
	}
	return errors.Join(errs...)
}

// build makes the reader of an instance from its config and secrets.
func build(cfg integrations.Config, env integrations.Env) (*history.O2, error) {
	m, err := ParseMap(cfg)
	if err != nil {
		return nil, err
	}
	timeout := cfg.Duration(FTimeout, 15*time.Second)
	return history.NewO2(history.O2Config{
		URL:      cfg.String(FURL),
		Org:      orDefault(cfg.String(FOrg), DefaultOrg),
		Stream:   cfg.String(FStream),
		User:     cfg.String(FUser),
		Password: env.Secrets[FPassword],
		Token:    env.Secrets[FToken],
		Step:     cfg.Duration(FStep, time.Minute),
		Timeout:  timeout,
		Map:      m,
		HTTP:     env.HTTP,
	})
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}

// Describe says in words why a query failed. Credentials are never in the
// text: the reader removes them from its errors, and nothing else here
// includes them.
func Describe(host string, err error) string {
	var se *history.StatusError
	switch {
	case errors.Is(err, integrations.ErrRefused):
		return fmt.Sprintf("%s is not in network.allow, so Panopticon may not connect to it: %v. Add the host to network.allow, or its address to this instance's allow_networks.", host, err)
	case errors.As(err, &se) && (se.Code == http.StatusUnauthorized || se.Code == http.StatusForbidden):
		return fmt.Sprintf("OpenObserve at %s refused the login (HTTP %d): check the user name and password, or the token, and that the user may read the organization.", host, se.Code)
	case errors.As(err, &se) && se.Code == http.StatusNotFound:
		return fmt.Sprintf("OpenObserve at %s answered 404: check the address and the organization.", host)
	case errors.As(err, &se):
		return fmt.Sprintf("OpenObserve at %s answered %s: %s", host, se.Status, se.Body)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("OpenObserve at %s did not answer in time.", host)
	}
	return fmt.Sprintf("Cannot reach OpenObserve at %s: %v.", host, err)
}

func (o2Type) Test(ctx context.Context, cfg integrations.Config, env integrations.Env) integrations.TestResult {
	host := hostOf(cfg.String(FURL))
	o, err := build(cfg, env)
	if err != nil {
		return integrations.TestResult{Summary: err.Error()}
	}
	if err := o.Ping(ctx); err != nil {
		return integrations.TestResult{Summary: Describe(host, err)}
	}
	n, _ := ParseMap(cfg)
	return integrations.TestResult{OK: true,
		Summary: fmt.Sprintf("OpenObserve at %s answered a query and accepted the login. %d map entries.", host, len(n)),
		Counts:  map[string]int{"mapEntries": len(n)}}
}

func (o2Type) New(cfg integrations.Config, env integrations.Env) (integrations.Instance, error) {
	o, err := build(cfg, env)
	if err != nil {
		return nil, err
	}
	return &instance{o: o, host: hostOf(cfg.String(FURL)), env: env, step: cfg.Duration(FStep, time.Minute)}, nil
}

type instance struct {
	o    *history.O2
	host string
	env  integrations.Env
	step time.Duration

	mu        sync.Mutex
	connected bool
	lastErr   string
	lastErrAt time.Time
}

// Run is one health check: a tiny query. It returns its failure so the
// supervisor records it and tries again on the interval.
func (i *instance) Run(ctx context.Context, _ integrations.Sink) error {
	err := i.o.Ping(ctx)
	i.mu.Lock()
	defer i.mu.Unlock()
	if err != nil {
		i.connected = false
		i.lastErr = Describe(i.host, err)
		i.lastErrAt = time.Now()
		return errors.New(i.lastErr)
	}
	i.connected, i.lastErr = true, ""
	return nil
}

func (i *instance) Discover(context.Context) (integrations.Inventory, error) {
	return integrations.Inventory{Nodes: []integrations.ExtNode{}}, nil
}

func (i *instance) Health() integrations.InstanceHealth {
	i.mu.Lock()
	defer i.mu.Unlock()
	return integrations.InstanceHealth{Connected: i.connected, LastError: i.lastErr, LastErrorAt: i.lastErrAt}
}

func (i *instance) Close(context.Context) error { return nil }

// HistoryRef is the query an item reads, for the rule test's answer; empty
// when no entry matches.
func (i *instance) HistoryRef(ref integrations.ItemRef) string {
	return i.o.Query(toRef(ref))
}

// HistoryHold is how long a value counts as reporting: OpenObserve answers
// once per step, so a longer silence means the item stopped reporting.
func (i *instance) HistoryHold() time.Duration { return 2 * i.step }

func toRef(ref integrations.ItemRef) history.ItemRef {
	return history.ItemRef{ID: ref.Node + "/" + ref.Key, Node: ref.Node, Key: ref.Key}
}

// History reads the values of one item.
func (i *instance) History(ctx context.Context, ref integrations.ItemRef, from, to time.Time) ([]integrations.Point, error) {
	s, why, err := i.o.Series(ctx, toRef(ref), from, to)
	if err != nil {
		return nil, errors.New(Describe(i.host, err))
	}
	if why != "" {
		return nil, fmt.Errorf("%w: %s", integrations.ErrNoHistory, why)
	}
	out := make([]integrations.Point, 0, len(s.Points))
	for _, p := range s.Points {
		if p.Num == nil {
			continue
		}
		out = append(out, integrations.Point{At: p.At, Value: *p.Num})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: returned no data for its query", integrations.ErrNoHistory)
	}
	return out, nil
}

var (
	_ integrations.HistorySource = (*instance)(nil)
)
