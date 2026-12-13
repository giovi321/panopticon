package settings

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/brokerref"
	"github.com/giovi321/panopticon/internal/config"
)

// Values move through this package in one shape per key type: string (also
// enum and secret), int, float64, bool, time.Duration and []string.

var cfgDurationType = reflect.TypeOf(config.Duration{})

// fieldByYAML finds the field of struct v whose yaml name is name, looking
// into inline structs.
func fieldByYAML(v reflect.Value, name string) (reflect.Value, bool) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		tag := sf.Tag.Get("yaml")
		if tag == "-" || !sf.IsExported() {
			continue
		}
		parts := strings.Split(tag, ",")
		inline := false
		for _, p := range parts[1:] {
			inline = inline || p == "inline"
		}
		if inline {
			if f, ok := fieldByYAML(v.Field(i), name); ok {
				return f, true
			}
			continue
		}
		if parts[0] == name {
			return v.Field(i), true
		}
	}
	return reflect.Value{}, false
}

// fieldAt walks the dotted yaml path from root. Pointers on the way are
// allocated when alloc is set, and end the walk (false) when nil otherwise.
func fieldAt(root reflect.Value, path string, alloc bool) (reflect.Value, bool) {
	v := root
	for _, name := range strings.Split(path, ".") {
		for v.Kind() == reflect.Ptr {
			if v.IsNil() {
				if !alloc {
					return reflect.Value{}, false
				}
				v.Set(reflect.New(v.Type().Elem()))
			}
			v = v.Elem()
		}
		if v.Kind() != reflect.Struct {
			return reflect.Value{}, false
		}
		f, ok := fieldByYAML(v, name)
		if !ok {
			return reflect.Value{}, false
		}
		v = f
	}
	return v, true
}

// readValue returns the value of key k in cfg; false when the config has no
// value there (a pointer that is nil).
func readValue(cfg *config.Config, k Key) (any, bool) {
	f, ok := fieldAt(reflect.ValueOf(cfg).Elem(), k.Path, false)
	if !ok {
		return nil, false
	}
	for f.Kind() == reflect.Ptr {
		if f.IsNil() {
			return nil, false
		}
		f = f.Elem()
	}
	switch {
	case f.Type() == cfgDurationType:
		return time.Duration(f.FieldByName("Duration").Int()), true
	case f.Kind() == reflect.String:
		return f.String(), true
	case f.Kind() == reflect.Int || f.Kind() == reflect.Int64:
		return int(f.Int()), true
	case f.Kind() == reflect.Float64:
		return f.Float(), true
	case f.Kind() == reflect.Bool:
		return f.Bool(), true
	case f.Kind() == reflect.Slice && f.Type().Elem().Kind() == reflect.String:
		return append([]string(nil), f.Interface().([]string)...), true
	}
	return nil, false
}

// writeValue sets key k in cfg to v, allocating pointers on the way.
func writeValue(cfg *config.Config, k Key, v any) error {
	f, ok := fieldAt(reflect.ValueOf(cfg).Elem(), k.Path, true)
	if !ok {
		return fmt.Errorf("%s: no such field in the config", k.Path)
	}
	for f.Kind() == reflect.Ptr {
		if f.IsNil() {
			f.Set(reflect.New(f.Type().Elem()))
		}
		f = f.Elem()
	}
	switch x := v.(type) {
	case time.Duration:
		if f.Type() == cfgDurationType {
			f.FieldByName("Duration").SetInt(int64(x))
			return nil
		}
	case string:
		if f.Kind() == reflect.String {
			f.SetString(x)
			return nil
		}
	case int:
		if f.Kind() == reflect.Int || f.Kind() == reflect.Int64 {
			f.SetInt(int64(x))
			return nil
		}
	case float64:
		if f.Kind() == reflect.Float64 {
			f.SetFloat(x)
			return nil
		}
	case bool:
		if f.Kind() == reflect.Bool {
			f.SetBool(x)
			return nil
		}
	case []string:
		if f.Kind() == reflect.Slice {
			f.Set(reflect.ValueOf(append([]string(nil), x...)))
			return nil
		}
	}
	return fmt.Errorf("%s: cannot store a %T in the config", k.Path, v)
}

// parseJSON decodes a stored or submitted value for k and checks it.
func parseJSON(k Key, raw json.RawMessage) (any, error) {
	if string(bytes.TrimSpace(raw)) == "null" {
		return nil, fmt.Errorf("%s: a value is required", k.Path)
	}
	var v any
	var err error
	switch k.Type {
	case "string", "enum":
		var s string
		if err = json.Unmarshal(raw, &s); err == nil {
			v = s
		}
	case "int":
		var f float64
		if err = json.Unmarshal(raw, &f); err == nil {
			if f != math.Trunc(f) || math.Abs(f) > 1<<53 {
				err = fmt.Errorf("want a whole number")
			}
			v = int(f)
		}
	case "float":
		var f float64
		if err = json.Unmarshal(raw, &f); err == nil {
			v = f
		}
	case "bool":
		var b bool
		if err = json.Unmarshal(raw, &b); err == nil {
			v = b
		}
	case "duration":
		var s string
		if err = json.Unmarshal(raw, &s); err == nil {
			v, err = parseDuration(s)
		}
	case "strings":
		var l []string
		if err = json.Unmarshal(raw, &l); err == nil {
			if l == nil {
				l = []string{}
			}
			v = l
		}
	default:
		return nil, fmt.Errorf("%s: a %s setting cannot be set this way", k.Path, k.Type)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %s", k.Path, errText(err))
	}
	if err := check(k, v); err != nil {
		return nil, fmt.Errorf("%s: %w", k.Path, err)
	}
	if k.Path == "auth.mode" && v == "none" {
		// Switching sign-in off is a decision of the file or the environment:
		// a saved value must not open the service to everyone.
		return nil, fmt.Errorf("%s: none can be set in the config file or the environment only", k.Path)
	}
	return v, nil
}

// parseEnv decodes an environment value for k and checks it.
func parseEnv(k Key, s string) (any, error) {
	var v any
	var err error
	switch k.Type {
	case "string", "enum":
		v = s
	case "int":
		var n int
		if n, err = strconv.Atoi(strings.TrimSpace(s)); err == nil {
			v = n
		}
	case "float":
		var f float64
		if f, err = strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
			v = f
		}
	case "bool":
		var b bool
		if b, err = strconv.ParseBool(strings.TrimSpace(s)); err == nil {
			v = b
		}
	case "duration":
		v, err = parseDuration(strings.TrimSpace(s))
	default:
		return nil, fmt.Errorf("a %s setting has no environment form", k.Type)
	}
	if err != nil {
		return nil, fmt.Errorf("%s", errText(err))
	}
	if err := check(k, v); err != nil {
		return nil, err
	}
	return v, nil
}

func parseDuration(s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("want a duration such as 5m or 90s")
	}
	return d, nil
}

func errText(err error) string {
	if _, ok := err.(*json.UnmarshalTypeError); ok {
		return "wrong type for this setting"
	}
	return err.Error()
}

// check applies the registry's range, pattern and enum rules.
func check(k Key, v any) error {
	var n float64
	hasNum := true
	switch x := v.(type) {
	case int:
		n = float64(x)
	case float64:
		n = x
	case time.Duration:
		n = x.Seconds()
	default:
		hasNum = false
	}
	if hasNum {
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return fmt.Errorf("must be a finite number")
		}
		if k.Min != nil && n < *k.Min {
			return fmt.Errorf("must be at least %s", num2s(*k.Min, k.Type))
		}
		if k.Max != nil && n > *k.Max {
			return fmt.Errorf("must be at most %s", num2s(*k.Max, k.Type))
		}
	}
	if s, ok := v.(string); ok {
		if len(k.Enum) > 0 {
			found := false
			for _, e := range k.Enum {
				found = found || e == s
			}
			if !found {
				return fmt.Errorf("must be one of %s", strings.Join(k.Enum, ", "))
			}
		}
		if k.Pattern != "" && s != "" && !regexp.MustCompile(k.Pattern).MatchString(s) {
			return fmt.Errorf("%q does not have the expected form", s)
		}
	}
	return nil
}

// checkSaved is the check of a value that is being saved, on top of check: a
// broker setting must name an MQTT broker integration. A value that is
// already stored is not checked again when it is read, so deleting a broker
// never changes what a consumer is set to; the consumer reports the gap.
func checkSaved(k Key, v any) error {
	if s, ok := v.(string); ok && k.Path == "triage.mqtt.broker" {
		return brokerref.Check(s)
	}
	return nil
}

func num2s(f float64, typ string) string {
	if typ == "duration" {
		return (time.Duration(f * float64(time.Second))).String()
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// display turns an internal value into the form shown and compared:
// durations as text.
func display(v any) any {
	if d, ok := v.(time.Duration); ok {
		return d.String()
	}
	return v
}

var (
	fieldOnce sync.Once
	fieldSet  map[string]bool
)

// hasField reports whether the config has a field for key path. A registered
// key can be ahead of its field; its value then lives in the resolved values
// only.
func hasField(path string) bool {
	fieldOnce.Do(func() {
		fieldSet = map[string]bool{}
		var probe config.Config
		for _, k := range keys {
			if k.Type == "list" || k.Type == "map" {
				continue
			}
			_, ok := fieldAt(reflect.ValueOf(&probe).Elem(), k.Path, true)
			fieldSet[k.Path] = ok
		}
	})
	return fieldSet[path]
}

// ApplyBootstrapEnv returns file with the environment value of every
// bootstrap key set. It runs no other check: it is for the keys needed before
// the database opens, such as its path.
func ApplyBootstrapEnv(file config.Config, getenv func(string) string) (config.Config, error) {
	cfg := file.Clone()
	for _, k := range keys {
		if k.Class != Bootstrap || k.Secret || k.Type == "list" || k.Type == "map" || k.Type == "strings" {
			continue
		}
		s := getenv(EnvName(k))
		if s == "" {
			continue
		}
		v, err := parseEnv(k, s)
		if err != nil {
			return config.Config{}, fmt.Errorf("%s (%s): %w", EnvName(k), k.Path, err)
		}
		if hasField(k.Path) {
			if err := writeValue(&cfg, k, v); err != nil {
				return config.Config{}, err
			}
		}
	}
	return cfg, nil
}
