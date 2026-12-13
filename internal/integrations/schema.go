package integrations

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// FieldType is the type of a config field. The UI renders each as a form
// control.
type FieldType string

const (
	FieldString FieldType = "string"
	// FieldNode is a node id, stored as text and picked from the nodes.
	FieldNode     FieldType = "node"
	FieldURL      FieldType = "url"
	FieldInt      FieldType = "int"
	FieldDuration FieldType = "duration"
	FieldBool     FieldType = "bool"
	FieldEnum     FieldType = "enum"
	// FieldList is a list of strings.
	FieldList FieldType = "list"
	// FieldObject is any JSON object, edited as JSON (include rules).
	FieldObject FieldType = "object"
	// FieldSecret holds a secret reference: env:NAME or file:NAME.
	FieldSecret FieldType = "secret_ref"
)

// Schema is a type's config fields, in form order.
type Schema struct {
	Fields []Field `json:"fields"`
	// URLField is the key of the url field whose host the secrets are bound
	// to. Empty when the type has no URL; secrets are then bound to "".
	URLField string `json:"urlField,omitempty"`
}

// Field is one config field.
type Field struct {
	Key   string    `json:"key"`
	Label string    `json:"label"`
	Type  FieldType `json:"type"`
	// Required fields must be present and not empty.
	Required bool `json:"required,omitempty"`
	// Default is used when the field is missing.
	Default     any    `json:"default,omitempty"`
	Help        string `json:"help,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	// Group puts the field under a heading; Advanced folds it away.
	Group    string `json:"group,omitempty"`
	Advanced bool   `json:"advanced,omitempty"`
	// Options are the values of an enum.
	Options []Option `json:"options,omitempty"`
	// Min and Max bound an int.
	Min *int `json:"min,omitempty"`
	Max *int `json:"max,omitempty"`
	// Schemes are the allowed URL schemes; empty means http and https.
	Schemes []string `json:"schemes,omitempty"`
	// Widget names a control of the UI that edits the field instead of
	// the generic form ("ha-selection" for the Home Assistant entity
	// picker). The config shape is the same either way.
	Widget string `json:"widget,omitempty"`
}

// Option is one value of an enum field.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// Common fields every instance has, whatever its type. The core reads
// them; the schema served to the UI lists them after the type's own, in
// the "Panopticon" group.
const (
	FieldInterval      = "interval"
	FieldAutoAdd       = "auto_add"
	FieldMerge         = "merge"
	FieldForgetAfter   = "forget_after"
	FieldAttachNode    = "attach_node"
	FieldAllowNetworks = "allow_networks"
)

// DefaultForgetAfter is how long a gone object's node is kept before it is
// forgotten (decision 2026-12-08).
const DefaultForgetAfter = 7 * 24 * time.Hour

// IntRef returns a pointer, for Field.Min and Field.Max.
func IntRef(v int) *int { return &v }

// commonFields are the fields the core adds to every schema.
func commonFields(m Manifest) []Field {
	var out []Field
	if m.Mode == ModePoll {
		iv := m.Interval
		if iv <= 0 {
			iv = time.Minute
		}
		out = append(out, Field{Key: FieldInterval, Label: "Poll every", Type: FieldDuration, Default: formatDuration(iv),
			Help: "Time between two polls, at least 10 s", Group: "Panopticon", Advanced: true})
	}
	auto, merge := "none", "off"
	if m.AutoAdd {
		auto = "all"
	}
	if m.Merge {
		merge = "auto"
	}
	if m.NoObjects {
		return append(out, attachField, allowField)
	}
	return append(out,
		Field{Key: FieldAutoAdd, Label: "New objects", Type: FieldEnum, Default: auto, Group: "Panopticon", Advanced: true,
			Options: []Option{{"all", "Add them to the map"}, {"none", "Wait in the inbox"}},
			Help:    "What happens to an object the source reports for the first time"},
		Field{Key: FieldMerge, Label: "Name or address match", Type: FieldEnum, Default: merge, Group: "Panopticon", Advanced: true,
			Options: []Option{{"auto", "Bind to the existing node"}, {"off", "Wait in the inbox"}},
			Help:    "An object whose name or address matches a node already on the map"},
		Field{Key: FieldForgetAfter, Label: "Forget gone objects after", Type: FieldDuration, Default: "7d", Group: "Panopticon", Advanced: true,
			Help: "0 never forgets. Nodes with edits on the map are kept as manual nodes"},
		attachField, allowField,
	)
}

var (
	attachField = Field{Key: FieldAttachNode, Label: "Show health on node", Type: FieldNode, Group: "Panopticon", Advanced: true,
		Placeholder: "home-assistant", Help: "A map node that gets the items integration/<id>/up and last_success_age"}
	allowField = Field{Key: FieldAllowNetworks, Label: "Also allow networks", Type: FieldList, Group: "Panopticon", Advanced: true,
		Placeholder: "127.0.0.1/32", Help: "CIDRs this instance may reach besides network.allow; loopback and link-local only when listed here"}
)

// FullSchema is the type's schema followed by the common fields.
func FullSchema(t Type) Schema {
	s := t.Schema()
	s.Fields = append(append([]Field(nil), s.Fields...), commonFields(t.Manifest())...)
	return s
}

var envName = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// ErrInvalid marks a config or request the core refuses.
var ErrInvalid = errors.New("invalid")

func invalidf(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// Normalize checks cfg against the schema and returns it with defaults
// filled in and unknown keys refused. Numbers from JSON arrive as float64
// and are kept so; durations stay text.
func (s Schema) Normalize(cfg Config) (Config, error) {
	known := map[string]Field{}
	for _, f := range s.Fields {
		known[f.Key] = f
	}
	for k := range cfg {
		if _, ok := known[k]; !ok {
			return nil, invalidf("config.%s: not a field of this type", k)
		}
	}
	out := Config{}
	var errs []error
	for _, f := range s.Fields {
		v, ok := cfg[f.Key]
		if !ok || v == nil || v == "" {
			if f.Required {
				errs = append(errs, invalidf("config.%s: %s is required", f.Key, strings.ToLower(f.Label)))
				continue
			}
			if f.Default != nil {
				out[f.Key] = f.Default
			}
			continue
		}
		nv, err := checkField(f, v)
		if err != nil {
			errs = append(errs, invalidf("config.%s: %s", f.Key, err))
			continue
		}
		out[f.Key] = nv
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return out, nil
}

func checkField(f Field, v any) (any, error) {
	switch f.Type {
	case FieldString, FieldNode:
		s, ok := v.(string)
		if !ok {
			return nil, errors.New("must be text")
		}
		if len(s) > 1024 {
			return nil, errors.New("longer than 1024 characters")
		}
		return s, nil
	case FieldURL:
		s, ok := v.(string)
		if !ok {
			return nil, errors.New("must be a URL")
		}
		u, err := url.Parse(s)
		if err != nil || u.Host == "" {
			return nil, errors.New("must be a URL with a host, like http://198.51.100.20:8123")
		}
		schemes := f.Schemes
		if len(schemes) == 0 {
			schemes = []string{"http", "https"}
		}
		if !oneOf(u.Scheme, schemes) {
			return nil, fmt.Errorf("scheme must be %s", strings.Join(schemes, " or "))
		}
		if u.User != nil {
			return nil, errors.New("must not carry a user or password; use a secret field")
		}
		return s, nil
	case FieldInt:
		var n float64
		switch x := v.(type) {
		case float64:
			n = x
		case int:
			n = float64(x)
		default:
			return nil, errors.New("must be a whole number")
		}
		if n != float64(int64(n)) {
			return nil, errors.New("must be a whole number")
		}
		if f.Min != nil && n < float64(*f.Min) {
			return nil, fmt.Errorf("at least %d", *f.Min)
		}
		if f.Max != nil && n > float64(*f.Max) {
			return nil, fmt.Errorf("at most %d", *f.Max)
		}
		return n, nil
	case FieldDuration:
		s, ok := v.(string)
		if !ok {
			return nil, errors.New(`must be a duration like "30s", "5m" or "7d"`)
		}
		d, err := parseDuration(s)
		if err != nil || d < 0 {
			return nil, errors.New(`must be a duration like "30s", "5m" or "7d"`)
		}
		if f.Key == FieldInterval && d < 10*time.Second {
			return nil, errors.New("at least 10s")
		}
		return s, nil
	case FieldBool:
		b, ok := v.(bool)
		if !ok {
			return nil, errors.New("must be true or false")
		}
		return b, nil
	case FieldEnum:
		s, ok := v.(string)
		if !ok {
			return nil, errors.New("must be text")
		}
		for _, o := range f.Options {
			if o.Value == s {
				return s, nil
			}
		}
		vals := make([]string, len(f.Options))
		for i, o := range f.Options {
			vals[i] = o.Value
		}
		return nil, fmt.Errorf("must be one of %s", strings.Join(vals, ", "))
	case FieldList:
		var list []string
		switch x := v.(type) {
		case []any:
			for _, e := range x {
				s, ok := e.(string)
				if !ok {
					return nil, errors.New("must be a list of text")
				}
				list = append(list, s)
			}
		case []string:
			list = x
		default:
			return nil, errors.New("must be a list of text")
		}
		if len(list) > 256 {
			return nil, errors.New("more than 256 entries")
		}
		if f.Key == FieldAllowNetworks {
			for _, c := range list {
				if _, err := netip.ParsePrefix(c); err != nil {
					return nil, fmt.Errorf("%q is not a CIDR like 198.51.100.0/24", c)
				}
			}
		}
		out := make([]any, len(list))
		for i, s := range list {
			out[i] = s
		}
		return out, nil
	case FieldObject:
		switch v.(type) {
		case map[string]any, []any:
			return v, nil
		}
		return nil, errors.New("must be a JSON object or list")
	case FieldSecret:
		s, ok := v.(string)
		if !ok {
			return nil, errors.New("must be a secret reference")
		}
		if _, err := ParseSecretRef(s); err != nil {
			return nil, err
		}
		return s, nil
	}
	return nil, fmt.Errorf("unknown field type %q", f.Type)
}

func oneOf(v string, set []string) bool {
	for _, s := range set {
		if s == v {
			return true
		}
	}
	return false
}

// parseDuration reads Go durations plus whole days ("7d").
func parseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if strings.HasSuffix(s, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
		if err != nil {
			return 0, err
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	return time.ParseDuration(s)
}

func formatDuration(d time.Duration) string {
	switch {
	case d <= 0:
		return "0s"
	case d%(24*time.Hour) == 0:
		return strconv.Itoa(int(d/(24*time.Hour))) + "d"
	case d%time.Hour == 0:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	case d%time.Minute == 0:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	}
	return d.String()
}
