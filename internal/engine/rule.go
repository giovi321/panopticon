package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	TypeThreshold    = "threshold"
	TypeAvailability = "availability"

	SevWarning  = "warning"
	SevCritical = "critical"

	// Gate modes of a rule: the notification gate's AI decides (default),
	// every paging event of the rule is sent (always) or held (never).
	GateAI     = "ai"
	GateAlways = "always"
	GateNever  = "never"
)

// Selector picks items by node id, item key, node kinds and node tags. Node
// and key are globs; empty means any. Kinds is a list: a node matches when
// its kind is one of them, and an empty list means any kind. Tags is a list:
// a node matches when it carries every one of them (all, not any), and an
// empty list means no tag is required.
type Selector struct {
	Node  string   `json:"node"`
	Key   string   `json:"key"`
	Kinds []string `json:"kinds"`
	Tags  []string `json:"tags"`
}

// UnmarshalJSON reads the selector over the receiver, so a PATCH changes only
// the fields it sends. The single form `"kind": "vm"` is still accepted: it
// replaces the kinds with that one kind, and `"kind": ""` clears them.
func (s *Selector) UnmarshalJSON(b []byte) error {
	var in struct {
		Node  *string   `json:"node"`
		Key   *string   `json:"key"`
		Kind  *string   `json:"kind"`
		Kinds *[]string `json:"kinds"`
		Tags  *[]string `json:"tags"`
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return err
	}
	if in.Kind != nil && in.Kinds != nil {
		return fmt.Errorf("selector: send kinds or the single form kind, not both")
	}
	if in.Node != nil {
		s.Node = *in.Node
	}
	if in.Key != nil {
		s.Key = *in.Key
	}
	if in.Kind != nil {
		s.Kinds = nil
		if k := strings.TrimSpace(*in.Kind); k != "" {
			s.Kinds = []string{k}
		}
	}
	if in.Kinds != nil {
		s.Kinds = *in.Kinds
	}
	if in.Tags != nil {
		s.Tags = *in.Tags
	}
	return nil
}

const (
	maxSelectorList = 32
	maxSelectorWord = 64
)

// cleanList trims, drops duplicates and checks a list of kinds or tags. It
// never returns nil, so the JSON form is [] and not null.
func cleanList(field string, in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" {
			return nil, fmt.Errorf("%s: an entry is empty", field)
		}
		if len(v) > maxSelectorWord {
			return nil, fmt.Errorf("%s %q: longer than %d characters", field, v, maxSelectorWord)
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	if len(out) > maxSelectorList {
		return nil, fmt.Errorf("%s: more than %d entries", field, maxSelectorList)
	}
	return out, nil
}

// Matches reports whether a node of the given id, kind and tags is selected.
func (s Selector) Matches(id, kind string, tags []string) bool {
	if sel := s.Node; sel != "" && !glob(sel, id) {
		return false
	}
	if len(s.Kinds) > 0 && !slices.Contains(s.Kinds, kind) {
		return false
	}
	for _, t := range s.Tags {
		if !slices.Contains(tags, t) {
			return false
		}
	}
	return true
}

// Rule is data, not code. Durations are Go duration strings such as "5m".
// An availability rule ignores Key and the conditions: it watches the state
// of the nodes it selects.
type Rule struct {
	ID         int64    `json:"id"`
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	Selector   Selector `json:"selector"`
	Raise      string   `json:"raise,omitempty"`
	RaiseFor   string   `json:"raiseFor"`
	Clear      string   `json:"clear,omitempty"`
	ClearFor   string   `json:"clearFor"`
	Worse      string   `json:"worse,omitempty"`
	WorseFor   string   `json:"worseFor,omitempty"` // defaults to RaiseFor
	StaleAfter string   `json:"staleAfter,omitempty"`
	Severity   string   `json:"severity"`
	Enabled    bool     `json:"enabled"`
	// Routes names the channels per event kind; a kind left out takes the
	// channel defaults from the config. Track decides which issues get a
	// vault issue note: always, lasting (default) or never.
	Routes Routes `json:"routes,omitempty"`
	Track  string `json:"track,omitempty"`
	// Digest "daily HH:MM" collects the rule's events for the paging
	// channels into one message a day at that time (digest time zone in the
	// config); "" sends each event. Vault and MQTT get every event either way.
	Digest string `json:"digest,omitempty"`
	// Triage is when the rule's issues go to the triage targets: on_open,
	// on_request (default) or off.
	Triage string `json:"triage,omitempty"`
	// Informational marks a rule whose issues wait for the owner without
	// being an incident (an image update). They stay listed, but light no
	// lamp of the stack light and count in no open-issues figure.
	Informational bool `json:"informational"`
	// Gate is the rule's notification gate mode: ai (default), always or
	// never. It applies only while the gate is on.
	Gate string `json:"gate,omitempty"`
	// MutedUntil holds the rule's issues back from the paging channels
	// until that time; the rule still evaluates. A time in the past, or
	// null, means not muted. MutedBy is the user who set it.
	MutedUntil *time.Time `json:"mutedUntil"`
	MutedBy    string     `json:"mutedBy,omitempty"`
	// MuteSet is when the mute was set while its end is still to be told to
	// the paging channels; zero once told.
	MuteSet time.Time `json:"-"`
	// Overrides are the per-node limits of the rule, never nil.
	Overrides []Override `json:"overrides"`
}

// MutedAt reports whether the rule's paging is held at time t.
func (r Rule) MutedAt(t time.Time) bool { return r.MutedUntil != nil && t.Before(*r.MutedUntil) }

// compiled is a validated rule with parsed conditions and durations.
type compiled struct {
	Rule
	raise, clear, worse  *Condition
	raiseFor, clearFor   time.Duration
	worseFor, staleAfter time.Duration
	// overrides holds the compiled merge of each override, keyed by
	// overrideKey(node, item key).
	overrides map[string]*compiled
}

func parseDur(field, s string, def time.Duration) (time.Duration, error) {
	if strings.TrimSpace(s) == "" {
		return def, nil
	}
	d, err := time.ParseDuration(strings.TrimSpace(s))
	if err != nil {
		return 0, fmt.Errorf("%s %q: not a duration such as 30s, 5m or 2h", field, s)
	}
	if d < 0 {
		return 0, fmt.Errorf("%s %q: must not be negative", field, s)
	}
	return d, nil
}

// Normalize fills defaults and validates the rule. It returns the rule as it
// should be stored.
func (r Rule) Normalize() (Rule, error) {
	c, err := compile(r)
	if err != nil {
		return r, err
	}
	return c.Rule, nil
}

func compile(r Rule) (*compiled, error) {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" {
		return nil, fmt.Errorf("name is required")
	}
	if r.Type == "" {
		r.Type = TypeThreshold
	}
	if r.Type != TypeThreshold && r.Type != TypeAvailability {
		return nil, fmt.Errorf("type %q: must be %s or %s", r.Type, TypeThreshold, TypeAvailability)
	}
	if r.Severity == "" {
		r.Severity = SevWarning
		if r.Type == TypeAvailability {
			r.Severity = SevCritical
		}
	}
	if r.Severity != SevWarning && r.Severity != SevCritical {
		return nil, fmt.Errorf("severity %q: must be %s or %s", r.Severity, SevWarning, SevCritical)
	}
	if r.Selector.Node == "" {
		r.Selector.Node = "*"
	}
	var lerr error
	if r.Selector.Kinds, lerr = cleanList("selector.kinds", r.Selector.Kinds); lerr != nil {
		return nil, lerr
	}
	if r.Selector.Tags, lerr = cleanList("selector.tags", r.Selector.Tags); lerr != nil {
		return nil, lerr
	}
	if err := r.normalizeRouting(); err != nil {
		return nil, err
	}
	if err := r.normalizeTriage(); err != nil {
		return nil, err
	}
	if r.Gate == "" {
		r.Gate = GateAI
	}
	if r.Gate != GateAI && r.Gate != GateAlways && r.Gate != GateNever {
		return nil, fmt.Errorf("gate: ai, always or never, not %q", r.Gate)
	}
	if d, err := NormalizeDigest(r.Digest); err != nil {
		return nil, err
	} else {
		r.Digest = d
	}
	c := &compiled{Rule: r}
	var err error
	defRaise, defClear := time.Duration(0), time.Duration(0)
	if r.Type == TypeAvailability {
		defRaise, defClear = 2*time.Minute, time.Minute
		r.Selector.Key = ""
		if len(r.Selector.Kinds) == 0 {
			r.Selector.Kinds = []string{"host"}
		}
		r.Raise, r.Clear, r.Worse, r.WorseFor = "", "", "", ""
	} else {
		if r.Selector.Key == "" {
			return nil, fmt.Errorf("selector.key is required for a threshold rule, for example fs_usage/*")
		}
		if r.Raise == "" {
			return nil, fmt.Errorf("raise is required, for example [VALUE] > 90")
		}
		if r.Clear == "" {
			return nil, fmt.Errorf("clear is required, for example [VALUE] < 85")
		}
		if cond, err := ParseCondition(r.Raise); err != nil {
			return nil, fmt.Errorf("raise: %w", err)
		} else {
			c.raise = &cond
		}
		if cond, err := ParseCondition(r.Clear); err != nil {
			return nil, fmt.Errorf("clear: %w", err)
		} else {
			c.clear = &cond
		}
		if r.Worse != "" {
			cond, err := ParseCondition(r.Worse)
			if err != nil {
				return nil, fmt.Errorf("worse: %w", err)
			}
			c.worse = &cond
		}
	}
	if c.raiseFor, err = parseDur("raiseFor", r.RaiseFor, defRaise); err != nil {
		return nil, err
	}
	if c.clearFor, err = parseDur("clearFor", r.ClearFor, defClear); err != nil {
		return nil, err
	}
	if c.worseFor, err = parseDur("worseFor", r.WorseFor, c.raiseFor); err != nil {
		return nil, err
	}
	if c.staleAfter, err = parseDur("staleAfter", r.StaleAfter, 0); err != nil {
		return nil, err
	}
	r.RaiseFor, r.ClearFor = shortDur(c.raiseFor), shortDur(c.clearFor)
	if r.WorseFor != "" {
		r.WorseFor = shortDur(c.worseFor)
	}
	if r.StaleAfter != "" {
		r.StaleAfter = shortDur(c.staleAfter)
	}
	if r.Overrides == nil {
		r.Overrides = []Override{}
	}
	c.Rule = r
	c.compileOverrides()
	return c, nil
}

func (c *compiled) matchesNode(id, kind string, tags []string) bool {
	return c.Selector.Matches(id, kind, tags)
}

// DefaultRules are seeded once into an empty rules table.
func DefaultRules() []Rule {
	return []Rule{
		{Name: "Disk usage", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "fs_usage/*"},
			Raise: "[VALUE] > 90", RaiseFor: "5m", Clear: "[VALUE] < 85", ClearFor: "5m",
			Worse: "[VALUE] > 95", Severity: SevWarning, Enabled: true},
		{Name: "Memory usage", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "memory_used"},
			Raise: "[VALUE] > 90", RaiseFor: "10m", Clear: "[VALUE] < 80", ClearFor: "10m",
			Severity: SevWarning, Enabled: true},
		{Name: "Failed systemd units", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "systemd_failed_units"},
			Raise: "[VALUE] > 0", RaiseFor: "2m", Clear: "[VALUE] == 0", ClearFor: "2m",
			Severity: SevWarning, Enabled: true},
		{Name: "RAID failed devices", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "*/raid_failed_devices"},
			Raise: "[VALUE] > 0", RaiseFor: "1m", Clear: "[VALUE] == 0", ClearFor: "5m",
			Severity: SevCritical, Enabled: true},
		{Name: "Machine unreachable", Type: TypeAvailability, Selector: Selector{Node: "*", Kinds: []string{"host", "vm"}},
			RaiseFor: "2m", ClearFor: "1m", Severity: SevCritical, Enabled: true},
		// Off until the owner switches it on. The probe thresholds already
		// debounce, so it adds no wait. The key also matches tcp, map and group
		// checks.
		{Name: "Check down", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "probe/*/up"},
			Raise: "[VALUE] == false", RaiseFor: "0s", Clear: "[VALUE] == true", ClearFor: "0s",
			Severity: SevWarning, Enabled: false},
	}
}

// shortDur writes 5m0s as 5m and 2h0m0s as 2h.
func shortDur(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// ParseDigest reads "daily HH:MM" into hour and minute.
func ParseDigest(s string) (hour, minute int, err error) {
	f := strings.Fields(s)
	if len(f) != 2 || f[0] != "daily" {
		return 0, 0, fmt.Errorf("digest %q: must be daily HH:MM, for example daily 08:00", s)
	}
	t, err := time.Parse("15:04", f[1])
	if err != nil {
		return 0, 0, fmt.Errorf("digest %q: must be daily HH:MM, for example daily 08:00", s)
	}
	return t.Hour(), t.Minute(), nil
}

// NormalizeDigest validates a digest setting and writes it as "daily HH:MM".
func NormalizeDigest(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	h, m, err := ParseDigest(s)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("daily %02d:%02d", h, m), nil
}

// NextDigest is the first time strictly after t at which a
// digest "daily HH:MM" in loc is sent.
func NextDigest(t time.Time, hour, minute int, loc *time.Location) time.Time {
	lt := t.In(loc)
	next := time.Date(lt.Year(), lt.Month(), lt.Day(), hour, minute, 0, 0, loc)
	for !next.After(t) {
		lt = lt.AddDate(0, 0, 1)
		next = time.Date(lt.Year(), lt.Month(), lt.Day(), hour, minute, 0, 0, loc)
	}
	return next
}
