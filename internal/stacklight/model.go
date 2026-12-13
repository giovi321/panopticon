// Package stacklight computes the signal tower ("stack light") of a
// issue, a node and the whole estate, so the UI and the MQTT topics show
// the same lamps (DECISIONS 2026-12-08).
//
// Red, yellow and green keep their IEC 60204-1 meaning: red is a fault to
// act on now (a critical issue or a node down), yellow is abnormal and to
// watch (a warning or a stale node), green is normal (nothing above in
// scope). Blue and white are assigned by the owner to Panopticon states; by
// default blue is "the agent answered and a decision waits" and white is
// "a maintenance window is on". Every lamp that applies is lit unless the
// owner chooses only the most severe one. A lamp blinks while what lit it
// has not been acknowledged yet.
package stacklight

import (
	"fmt"
	"sort"
	"strings"

	"github.com/giovi321/panopticon/internal/brokerref"
)

// Lamp colours, top to bottom on the tower.
const (
	Red    = "red"
	Yellow = "yellow"
	Green  = "green"
	Blue   = "blue"
	White  = "white"
)

// Order is the lamp order on a five-lamp tower, top to bottom. A three-lamp
// tower has the first three, a four-lamp tower the first four.
var Order = []string{Red, Yellow, Green, Blue, White}

// Lamp states.
const (
	Off   = "off"
	On    = "on"
	Blink = "blink"
)

// Signals that blue and white can be assigned to.
const (
	SignalDecision    = "decision_waiting" // the agent answered, a decision waits
	SignalMaintenance = "maintenance"      // a maintenance window is on
	SignalThinking    = "agent_thinking"   // the agent is working on an issue
	SignalSnoozed     = "snoozed"          // an issue is snoozed
	SignalNone        = "none"             // the lamp stays off
)

// Signals lists the assignable signals in menu order.
var Signals = []string{SignalDecision, SignalMaintenance, SignalThinking, SignalSnoozed, SignalNone}

// Blink rules per lamp.
const (
	BlinkUntilSeen = "until_seen"
	BlinkNever     = "never"
)

// Modes for several states at once.
const (
	ModeAll        = "all"         // light every lamp that applies
	ModeMostSevere = "most_severe" // only the most severe lit lamp
)

// Blinks says which lamps blink until seen. Green and white never blink:
// nothing about "normal" or a planned window needs acknowledging.
type Blinks struct {
	Red    string `json:"red"`
	Yellow string `json:"yellow"`
	Blue   string `json:"blue"`
}

// Settings are the owner's choices, stored under the settings key
// "stacklight".
type Settings struct {
	// Lamps is 3, 4 or 5: red, yellow, green, then blue, then white.
	Lamps int `json:"lamps"`
	// Blue and White are the signals those lamps show (Signals).
	Blue  string `json:"blue"`
	White string `json:"white"`
	// Mode is ModeAll or ModeMostSevere.
	Mode  string `json:"mode"`
	Blink Blinks `json:"blink"`
	// RateHz is the blink rate, 1 or 2 (IEC 60073 asks for a slow flash).
	RateHz int `json:"rateHz"`
	// AckOnOpen: opening the issue page acknowledges the issue.
	AckOnOpen bool `json:"ackOnOpen"`
	// AckOnDecision: a decision (snooze, unsnooze, ignore, ask the agent)
	// acknowledges the issue.
	AckOnDecision bool `json:"ackOnDecision"`
	// HostRows shows the tower in place of the lozenge in host tables.
	HostRows bool `json:"hostRows"`
	// GreenOnHealthy lights green on a healthy host. Off by default, so a
	// calm fleet stays grey (Quiet When Healthy).
	GreenOnHealthy bool `json:"greenOnHealthy"`
	// Broker is the MQTT broker integration the towers are published on;
	// empty is the default broker.
	Broker string `json:"broker"`
}

// Default is the owner-confirmed default (2026-12-08).
func Default() Settings {
	return Settings{
		Lamps: 5, Blue: SignalDecision, White: SignalMaintenance, Mode: ModeAll,
		Blink:  Blinks{Red: BlinkUntilSeen, Yellow: BlinkUntilSeen, Blue: BlinkUntilSeen},
		RateHz: 1, AckOnOpen: true, AckOnDecision: true, HostRows: true, GreenOnHealthy: false,
	}
}

func oneOf(field, v string, allowed ...string) error {
	for _, a := range allowed {
		if v == a {
			return nil
		}
	}
	return fmt.Errorf("%s: %q must be one of %s", field, v, strings.Join(allowed, ", "))
}

// Validate checks every field and names the first one that is wrong.
func (s Settings) Validate() error {
	if s.Lamps < 3 || s.Lamps > 5 {
		return fmt.Errorf("lamps: %d must be 3, 4 or 5", s.Lamps)
	}
	if err := oneOf("blue", s.Blue, Signals...); err != nil {
		return err
	}
	if err := oneOf("white", s.White, Signals...); err != nil {
		return err
	}
	if s.Blue == s.White && s.Blue != SignalNone {
		return fmt.Errorf("white: %q is already on blue; give each lamp its own state", s.White)
	}
	if err := oneOf("mode", s.Mode, ModeAll, ModeMostSevere); err != nil {
		return err
	}
	for _, b := range []struct{ f, v string }{{"blink.red", s.Blink.Red}, {"blink.yellow", s.Blink.Yellow}, {"blink.blue", s.Blink.Blue}} {
		if err := oneOf(b.f, b.v, BlinkUntilSeen, BlinkNever); err != nil {
			return err
		}
	}
	if s.RateHz != 1 && s.RateHz != 2 {
		return fmt.Errorf("rateHz: %d must be 1 or 2", s.RateHz)
	}
	return nil
}

// CheckBroker refuses a broker that is not an MQTT broker integration. It is
// the check of a save, not of Validate: settings already stored are read back
// whatever their broker, so deleting a broker never resets the other
// settings, and the publisher reports the missing broker at each tick.
func (s Settings) CheckBroker() error {
	if err := brokerref.Check(s.Broker); err != nil {
		return fmt.Errorf("broker: %w", err)
	}
	return nil
}

// Colours lists the lamps the tower has, top to bottom.
func (s Settings) Colours() []string {
	n := s.Lamps
	if n < 3 || n > 5 {
		n = 5
	}
	return Order[:n]
}

// signalLamp is the lamp a signal shows on, or "" when it has none.
func (s Settings) signalLamp(signal string) string {
	if s.Lamps >= 4 && s.Blue == signal {
		return Blue
	}
	if s.Lamps >= 5 && s.White == signal {
		return White
	}
	return ""
}

// Unlit lists the signals assigned to blue or white whose lamp the tower
// does not have: with 4 lamps, white's signal is not shown. The Settings
// screen says so in one line.
func (s Settings) Unlit() []string {
	var out []string
	if s.Lamps < 4 && s.Blue != SignalNone {
		out = append(out, s.Blue)
	}
	if s.Lamps < 5 && s.White != SignalNone {
		out = append(out, s.White)
	}
	return out
}

// Lamp is one lamp of a tower. Why says what lit it ("1 critical");
// Detail names the issues or nodes, at most three.
type Lamp struct {
	Colour string `json:"color"`
	State  string `json:"state"`
	Why    string `json:"why,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Items lists what lights the lamp, up to MaxItems, so a client can
	// show each title in full and link an issue to its page.
	Items []Item `json:"items,omitempty"`
}

// MaxItems bounds Lamp.Items.
const MaxItems = 5

// Item is one issue or node behind a lamp. Issue is the issue id, 0
// for a node.
type Item struct {
	Issue int64 `json:"issue,omitempty"`
	// Ref is the issue's reference, "#256" or "L27"; empty for a node.
	Ref   string `json:"ref,omitempty"`
	Title string `json:"title"`
}

// Tower is the lamps top to bottom and the blink rate.
type Tower struct {
	Lamps  []Lamp `json:"lamps"`
	RateHz int    `json:"rateHz"`
}

// State returns the state of the lamp of that colour, Off when the tower
// has no such lamp.
func (t Tower) State(colour string) string {
	for _, l := range t.Lamps {
		if l.Colour == colour {
			return l.State
		}
	}
	return Off
}

// IssueFacts is what the tower needs to know about one issue. The
// engine-facing part (FromIssue) fills it.
type IssueFacts struct {
	ID       int64
	Ref      string
	Title    string
	Node     string
	Severity string // critical, warning
	State    string // open, snoozed, ignored, resolved
	// Unseen: the last raise or worsening is newer than the last
	// acknowledgement.
	Unseen bool
	// DecisionWaiting: the agent answered and the owner has taken no
	// decision since, while the issue is open.
	DecisionWaiting bool
	// AnswerUnseen: a decision waits and the answer is newer than the last
	// acknowledgement.
	AnswerUnseen bool
	Thinking     bool
	// Maintenance: a maintenance window holds paging for the node now.
	Maintenance bool
	// RuleMuted: the issue's rule is muted now. The issue still lights
	// its lamp, but it does not blink.
	RuleMuted bool
	// Informational: the issue's rule is informational (an image update).
	// The node and estate towers ignore it; its own tower still shows it.
	Informational bool
	// Held: a node hold pauses paging for the issue's node now. It counts
	// like a snooze: lit, not blinking, and the snoozed signal says "held".
	Held bool
}

// NodeFacts is what the tower needs to know about one node.
type NodeFacts struct {
	ID          string
	Name        string
	State       string // up, down, stale, unknown
	Maintenance bool
}

// lit collects what lights one lamp.
type lit struct {
	blink bool
	words map[string]int // "critical" -> 2
	names []string
	items []Item
}

func (l *lit) add(word, name string, blink bool, id int64, ref string) {
	if l.words == nil {
		l.words = map[string]int{}
	}
	l.words[word]++
	l.blink = l.blink || blink
	for _, n := range l.names {
		if n == name {
			return
		}
	}
	if name != "" {
		l.names = append(l.names, name)
		l.items = append(l.items, Item{Issue: id, Ref: ref, Title: name})
	}
}

// plural words for the lamp captions.
var plural = map[string]string{
	"critical": "critical", "warning": "warnings", "down": "down", "stale": "stale",
	"to decide": "to decide", "in maintenance": "in maintenance", "agent working": "agent working",
	"snoozed": "snoozed", "held": "held", "resolved": "resolved", "nothing open": "nothing open", "maintenance window on": "maintenance windows on",
}

// wordOrder keeps captions stable: "1 critical, 1 down".
var wordOrder = []string{"critical", "down", "warning", "stale", "to decide", "agent working", "snoozed", "held", "in maintenance", "maintenance window on", "resolved", "nothing open"}

func (l *lit) why() (string, string, []Item) {
	var parts []string
	for _, w := range wordOrder {
		n, ok := l.words[w]
		if !ok {
			continue
		}
		switch {
		case w == "nothing open" || w == "resolved":
			parts = append(parts, w)
		case n == 1:
			parts = append(parts, "1 "+w)
		default:
			parts = append(parts, fmt.Sprintf("%d %s", n, plural[w]))
		}
	}
	names := l.names
	more := ""
	if len(names) > 3 {
		more = fmt.Sprintf(" and %d more", len(names)-3)
		names = names[:3]
	}
	detail := strings.Join(names, ", ") + more
	items := l.items
	if len(items) > MaxItems {
		items = items[:MaxItems]
	}
	return strings.Join(parts, ", "), detail, items
}

// builder gathers the lit lamps of one scope.
type builder struct {
	s     Settings
	lamps map[string]*lit
	ref   string // reference of the issue being added
}

func newBuilder(s Settings) *builder { return &builder{s: s, lamps: map[string]*lit{}} }

func (b *builder) light(colour, word, name string, blink bool, id int64) {
	if colour == "" {
		return
	}
	l := b.lamps[colour]
	if l == nil {
		l = &lit{}
		b.lamps[colour] = l
	}
	l.add(word, name, blink, id, b.ref)
}

func (b *builder) signal(sig, word, name string, blink bool, id int64) {
	lamp := b.s.signalLamp(sig)
	if lamp == Blue {
		blink = blink && b.s.Blink.Blue == BlinkUntilSeen
	} else {
		blink = false
	}
	b.light(lamp, word, name, blink, id)
}

// issue lights the lamps one open or snoozed issue asks for. Ignored
// and resolved issues light nothing here.
func (b *builder) issue(p IssueFacts) {
	if p.State != "open" && p.State != "snoozed" {
		return
	}
	b.ref = p.Ref
	defer func() { b.ref = "" }()
	// An issue not yet seen blinks, unless it is snoozed (a decision was
	// taken) or held (a node hold) or a maintenance window holds its paging (it is expected) or its rule is muted.
	fresh := p.Unseen && p.State == "open" && !p.Maintenance && !p.RuleMuted && !p.Held
	switch p.Severity {
	case "critical":
		b.light(Red, "critical", p.Title, fresh && b.s.Blink.Red == BlinkUntilSeen, p.ID)
	default:
		b.light(Yellow, "warning", p.Title, fresh && b.s.Blink.Yellow == BlinkUntilSeen, p.ID)
	}
	if p.DecisionWaiting {
		b.signal(SignalDecision, "to decide", p.Title, p.AnswerUnseen, p.ID)
	}
	if p.Thinking {
		b.signal(SignalThinking, "agent working", p.Title, false, p.ID)
	}
	if p.State == "snoozed" {
		b.signal(SignalSnoozed, "snoozed", p.Title, false, p.ID)
	} else if p.Held {
		b.signal(SignalSnoozed, "held", p.Title, false, p.ID)
	}
	if p.Maintenance {
		b.signal(SignalMaintenance, "in maintenance", p.Title, false, p.ID)
	}
}

func (b *builder) node(n NodeFacts) {
	name := n.Name
	if name == "" {
		name = n.ID
	}
	switch n.State {
	case "down":
		b.light(Red, "down", name, false, 0)
	case "stale":
		b.light(Yellow, "stale", name, false, 0)
	case "off":
		// Switched off on purpose: no lamp.
	}
	if n.Maintenance {
		b.signal(SignalMaintenance, "in maintenance", name, false, 0)
	}
}

// severity order for ModeMostSevere.
var severity = []string{Red, Yellow, Blue, White, Green}

func (b *builder) tower() Tower {
	if b.s.Mode == ModeMostSevere {
		for _, c := range severity {
			if b.lamps[c] != nil {
				for k := range b.lamps {
					if k != c {
						delete(b.lamps, k)
					}
				}
				break
			}
		}
	}
	rate := b.s.RateHz
	if rate != 2 {
		rate = 1
	}
	t := Tower{RateHz: rate}
	for _, c := range b.s.Colours() {
		lamp := Lamp{Colour: c, State: Off}
		if l := b.lamps[c]; l != nil {
			lamp.State = On
			if l.blink {
				lamp.State = Blink
			}
			lamp.Why, lamp.Detail, lamp.Items = l.why()
		}
		t.Lamps = append(t.Lamps, lamp)
	}
	return t
}

func (b *builder) faulty() bool { return b.lamps[Red] != nil || b.lamps[Yellow] != nil }

// ForIssue is the tower of one issue. A resolved issue shows green;
// an ignored one shows nothing.
func ForIssue(s Settings, p IssueFacts) Tower {
	b := newBuilder(s)
	b.issue(p)
	if p.State == "resolved" {
		b.light(Green, "resolved", "", false, 0)
	}
	return b.tower()
}

// ForNode is the tower of one node: its availability, its open and snoozed
// issues and its maintenance window. Green lights on a healthy node only
// with GreenOnHealthy. A node in state unknown with no issue shows
// nothing: there is no data.
func ForNode(s Settings, n NodeFacts, issues []IssueFacts) Tower {
	b := newBuilder(s)
	open := 0
	for _, p := range issues {
		if p.Informational {
			continue
		}
		if p.State == "open" || p.State == "snoozed" {
			open++
		}
		b.issue(p)
	}
	b.node(n)
	if s.GreenOnHealthy && !b.faulty() && n.State == "up" && open == 0 {
		b.light(Green, "nothing open", "", false, 0)
	}
	return b.tower()
}

// ForEstate is the tower of everything: every node, every open and snoozed
// issue, and any maintenance window on. Green lights when there is data
// and nothing lights red or yellow.
func ForEstate(s Settings, nodes []NodeFacts, issues []IssueFacts, windowOn bool) Tower {
	b := newBuilder(s)
	counted := 0
	for _, p := range issues {
		if p.Informational {
			continue
		}
		counted++
		b.issue(p)
	}
	for _, n := range nodes {
		b.node(n)
	}
	if windowOn && b.lamps[s.signalLamp(SignalMaintenance)] == nil {
		b.signal(SignalMaintenance, "maintenance window on", "", false, 0)
	}
	if (len(nodes) > 0 || counted > 0) && !b.faulty() {
		b.light(Green, "nothing open", "", false, 0)
	}
	return b.tower()
}

// NodeIssues groups issues by node, matching ids case-insensitively.
func NodeIssues(issues []IssueFacts) map[string][]IssueFacts {
	out := map[string][]IssueFacts{}
	for _, p := range issues {
		k := strings.ToLower(p.Node)
		out[k] = append(out[k], p)
	}
	for k := range out {
		sort.Slice(out[k], func(i, j int) bool { return out[k][i].ID < out[k][j].ID })
	}
	return out
}

// IssuesOf returns the issues of node n from NodeIssues, by id or by
// name.
func IssuesOf(byNode map[string][]IssueFacts, n NodeFacts) []IssueFacts {
	ps := byNode[strings.ToLower(n.ID)]
	if n.Name != "" && !strings.EqualFold(n.Name, n.ID) {
		ps = append(ps, byNode[strings.ToLower(n.Name)]...)
	}
	return ps
}
