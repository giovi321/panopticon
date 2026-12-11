// Package replay records the MQTT messages Panopticon reads and replays
// them through the rule engine on a fake clock, for the cutover comparison
// with the n8n alerts (PLAN A16, B9).
package replay

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/ingest"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"github.com/giovi321/panopticon/internal/topo"
)

// Message is one recorded MQTT message, one JSON object per line. Payload
// is the text, or base64 when B64 is set (payloads that are not UTF-8).
type Message struct {
	T        time.Time `json:"t"`
	Topic    string    `json:"topic"`
	Payload  string    `json:"payload"`
	B64      bool      `json:"b64,omitempty"`
	Retained bool      `json:"retained,omitempty"`
}

// NewMessage builds a message from what the broker delivered.
func NewMessage(at time.Time, topic string, payload []byte, retained bool) Message {
	m := Message{T: at.UTC(), Topic: topic, Retained: retained}
	if utf8.Valid(payload) {
		m.Payload = string(payload)
	} else {
		m.Payload, m.B64 = base64.StdEncoding.EncodeToString(payload), true
	}
	return m
}

// Bytes is the payload as the broker sent it.
func (m Message) Bytes() ([]byte, error) {
	if m.B64 {
		return base64.StdEncoding.DecodeString(m.Payload)
	}
	return []byte(m.Payload), nil
}

// Writer appends messages to a recording, one line each.
type Writer struct {
	w *bufio.Writer
}

func NewWriter(w io.Writer) *Writer { return &Writer{w: bufio.NewWriter(w)} }

// Write appends one message and flushes, so a recording stopped at any time
// is complete up to its last line.
func (w *Writer) Write(m Message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if _, err := w.w.Write(append(b, '\n')); err != nil {
		return err
	}
	return w.w.Flush()
}

// Read reads a recording. A last line cut short (the recorder was killed
// while writing) is skipped; any other bad line is an error.
func Read(r io.Reader) ([]Message, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	var out []Message
	var bad error
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if bad != nil {
			return nil, bad
		}
		var m Message
		if err := json.Unmarshal([]byte(line), &m); err != nil || m.T.IsZero() || m.Topic == "" {
			bad = fmt.Errorf("line %d: not a recorded message", n)
			continue
		}
		out = append(out, m)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].T.Before(out[j].T) })
	return out, nil
}

// Options configure a replay.
type Options struct {
	// Topics of server-status-go, as in the config.
	BaseTopic       string
	DiscoveryPrefix string

	StaleAfter time.Duration
	Settle     time.Duration
	BootGrace  time.Duration

	// Rules replace the default rules when set; Nodes and Links seed the
	// map (from a copy of the live database). MapFile, when set, is an
	// outage-dependencies.json imported on top.
	Rules   []engine.Rule
	Nodes   []state.Node
	Links   []topo.Link
	MapFile []byte

	// Tail keeps the clock running after the last message, so raises in
	// flight settle.
	Tail time.Duration
}

// Fold is a node folded into an issue.
type Fold struct {
	Node string    `json:"node"`
	Name string    `json:"name"`
	At   time.Time `json:"at"`
}

// Issue is an issue the replay opened.
type Issue struct {
	ID       int64          `json:"id"`
	Node     string         `json:"node"`
	Rule     string         `json:"rule"`
	ItemKey  string         `json:"itemKey,omitempty"`
	Title    string         `json:"title"`
	Severity string         `json:"severity"`
	Opened   time.Time      `json:"opened"`
	Resolved time.Time      `json:"resolved,omitzero"`
	Folds    []Fold         `json:"folds"`
	Events   []engine.Event `json:"events"`
}

// Result is what a replay produced.
type Result struct {
	From     time.Time `json:"from"`
	To       time.Time `json:"to"`
	Messages int       `json:"messages"`
	Issues   []Issue   `json:"issues"`
}

const tick = 15 * time.Second

// Run replays the messages through a fresh engine on a temporary database.
// The clock follows the recording: the engine evaluates every 15 s and one
// second after each message, as the live loop does.
func Run(msgs []Message, o Options) (Result, error) {
	if len(msgs) == 0 {
		return Result{}, fmt.Errorf("the recording holds no messages")
	}
	if o.BaseTopic == "" {
		o.BaseTopic = "server-status"
	}
	if o.DiscoveryPrefix == "" {
		o.DiscoveryPrefix = "homeassistant"
	}
	if o.StaleAfter <= 0 {
		o.StaleAfter = 5 * time.Minute
	}
	dir, err := os.MkdirTemp("", "panopticon-replay-")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(dir)
	db, err := store.Open(filepath.Join(dir, "replay.db"))
	if err != nil {
		return Result{}, err
	}
	defer db.Close()

	now := msgs[0].T.Truncate(time.Second)
	clock := func() time.Time { return now }
	st := state.New(clock, o.StaleAfter)
	if len(o.Nodes) > 0 {
		nodes := make([]state.Node, len(o.Nodes))
		for i, n := range o.Nodes {
			n.Availability, n.AvailabilityAt, n.LastSeen = "", time.Time{}, time.Time{}
			nodes[i] = n
		}
		if err := db.SaveNodes(nodes); err != nil {
			return Result{}, err
		}
		st.Load(nodes, nil)
	}
	for _, l := range o.Links {
		if _, err := db.InsertLink(l); err != nil {
			return Result{}, fmt.Errorf("link %s -> %s: %w", l.From, l.To, err)
		}
	}
	for _, r := range o.Rules {
		n, err := r.Normalize()
		if err != nil {
			return Result{}, fmt.Errorf("rule %q: %w", r.Name, err)
		}
		if _, err := db.InsertRule(n); err != nil {
			return Result{}, err
		}
	}
	mp, err := topo.New(db, st, clock)
	if err != nil {
		return Result{}, err
	}
	if len(o.MapFile) > 0 {
		if _, err := mp.Import(o.MapFile); err != nil {
			return Result{}, fmt.Errorf("map file: %w", err)
		}
	}
	eng := engine.New(db, st, clock, o.StaleAfter, nil)
	eng.SetDeps(mp, o.Settle)
	eng.SetBootGrace(o.BootGrace)
	if err := eng.Load(); err != nil {
		return Result{}, err
	}
	ss := &ingest.ServerStatus{Base: o.BaseTopic, Discovery: o.DiscoveryPrefix, State: st, Now: clock}

	next := now
	var evalAt time.Time
	advance := func(to time.Time) {
		for {
			at := next
			if !evalAt.IsZero() && evalAt.Before(at) {
				at = evalAt
			}
			if at.After(to) {
				break
			}
			now = at
			eng.Evaluate()
			if at.Equal(evalAt) {
				evalAt = time.Time{}
			}
			if at.Equal(next) {
				next = next.Add(tick)
			}
		}
		now = to
	}
	for _, m := range msgs {
		advance(m.T)
		b, err := m.Bytes()
		if err != nil {
			return Result{}, fmt.Errorf("message at %s on %s: %w", m.T.Format(time.RFC3339), m.Topic, err)
		}
		ss.Handle(m.Topic, b, m.Retained)
		if evalAt.IsZero() {
			evalAt = m.T.Add(time.Second)
		}
	}
	end := msgs[len(msgs)-1].T.Add(time.Second)
	if o.Tail > 0 {
		end = end.Add(o.Tail)
	}
	advance(end)

	return collect(db, msgs[0].T, end, len(msgs))
}

func collect(db *store.Store, from, to time.Time, n int) (Result, error) {
	res := Result{From: from, To: to, Messages: n, Issues: []Issue{}}
	ps, err := db.Issues(true)
	if err != nil {
		return res, err
	}
	rules, err := db.ListRules()
	if err != nil {
		return res, err
	}
	names := map[int64]string{}
	for _, r := range rules {
		names[r.ID] = r.Name
	}
	folds, err := db.Folds()
	if err != nil {
		return res, err
	}
	byIssue := map[int64][]Fold{}
	for _, f := range folds {
		byIssue[f.IssueID] = append(byIssue[f.IssueID], Fold{Node: f.Node, Name: f.Name, At: f.At})
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].ID < ps[j].ID })
	for _, p := range ps {
		fs := byIssue[p.ID]
		if fs == nil {
			fs = []Fold{}
		}
		res.Issues = append(res.Issues, Issue{ID: p.ID, Node: p.Node, Rule: names[p.RuleID], ItemKey: p.ItemKey,
			Title: p.Title, Severity: p.Severity, Opened: p.Opened, Resolved: p.Resolved, Folds: fs, Events: p.Events})
	}
	return res, nil
}

// Text writes the result as lines a person reads: one per issue, with its
// folds.
func (r Result) Text(w io.Writer, loc *time.Location) {
	if loc == nil {
		loc = time.UTC
	}
	f := func(t time.Time) string { return t.In(loc).Format("2006-01-02 15:04:05") }
	fmt.Fprintf(w, "Replay %s to %s, %d messages, %d issues\n", f(r.From), f(r.To), r.Messages, len(r.Issues))
	for _, p := range r.Issues {
		closed := "still open"
		if !p.Resolved.IsZero() {
			closed = "closed " + f(p.Resolved)
		}
		fmt.Fprintf(w, "%s opened %s, %s: %s [%s, %s, %s]\n", engine.LocalRef(p.ID), f(p.Opened), closed, p.Title, p.Node, p.Rule, p.Severity)
		for _, fd := range p.Folds {
			fmt.Fprintf(w, "    folded %s at %s\n", fd.Node, f(fd.At))
		}
	}
}
