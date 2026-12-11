// Package demo holds fixed sample data so the front end has something to show
// before the engine exists. The whole sample estate is invented: the Harbour
// Lane lab, one site, domain example.net, LAN 10.0.0.0/24.
package demo

import (
	_ "embed"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
)

type Host struct {
	Name     string   `json:"name"`
	State    string   `json:"state"` // up, down, warning
	CPU      *float64 `json:"cpu"`
	Mem      *float64 `json:"mem"`
	Disk     *float64 `json:"disk"`
	TempC    *float64 `json:"tempC"`
	LastSeen string   `json:"lastSeen"`
}

type Event struct {
	At   string `json:"at"`
	Who  string `json:"who"` // core, agent, me
	Text string `json:"text"`
}

type Issue struct {
	ID       int      `json:"id"`
	Title    string   `json:"title"`
	Severity string   `json:"severity"` // critical, warning
	Root     string   `json:"root"`
	Children []string `json:"children"`
	Opened   string   `json:"opened"`
	Snoozed  string   `json:"snoozedUntil,omitempty"`
	Triage   string   `json:"triage"` // idle, thinking, answered, failed
	Ref      string   `json:"ref"`
	Events   []Event  `json:"events"`
}

// MapJSON is the sample estate's map in the outage-dependencies format: the
// hosts, the uplink and the services that -demo imports at start.
//
//go:embed map.json
var MapJSON []byte

func f(v float64) *float64 { return &v }

// HostID is the node id of a sample host: its name in lower case.
func HostID(name string) string { return strings.ToLower(name) }

func Hosts() []Host {
	now := time.Now().UTC().Format(time.RFC3339)
	down := time.Now().UTC().Add(-12 * time.Minute).Format(time.RFC3339)
	gone := time.Now().UTC().Add(-3 * 24 * time.Hour).Format(time.RFC3339)
	return []Host{
		{"orion", "up", f(18), f(54), f(64), f(47), now},
		{"pike", "up", f(41), f(37), f(52), nil, now},
		{"marlin", "up", f(27), f(61), f(58), nil, now},
		{"nimbus", "up", f(31), f(68), f(57), f(52), now},
		{"kestrel", "warning", f(3), f(21), f(78), f(44), now},
		{"wren", "warning", f(22), f(38), f(31), f(74), now},
		{"finch", "down", nil, nil, nil, nil, down},
		{"heron", "down", nil, nil, nil, nil, gone},
	}
}

func Issues() []Issue {
	at := func(minsAgo int) string {
		return time.Now().UTC().Add(-time.Duration(minsAgo) * time.Minute).Format(time.RFC3339)
	}
	return []Issue{
		{
			ID: 42, Title: "sw-attic unreachable", Severity: "critical", Root: "sw-attic",
			Children: []string{"ap-loft", "finch"}, Opened: at(12), Triage: "thinking",
			Ref: "L42",
			Events: []Event{
				{at(12), "core", "Raised: no answer to ping, 3 probes"},
				{at(12), "core", "Folded in ap-loft and finch, reached through sw-attic"},
				{at(11), "core", "Paging held: maintenance window Attic switch firmware"},
				{at(10), "core", "Sent to triage"},
			},
		},
		{
			ID: 41, Title: "kestrel sdb failing", Severity: "critical", Root: "kestrel",
			Opened: at(300), Triage: "answered", Ref: "41",
			Events: []Event{
				{at(300), "core", "Raised: disk health score 10, below 30"},
				{at(298), "alex", "Asked the agent"},
				{at(295), "triage", "sdb has 312 reallocated and 8 pending sectors and failed its last extended self-test. md1 still runs on sda alone if sdb drops out; order a 4 TB replacement and start the rebuild when it arrives"},
			},
		},
	}
}

// Channels are the sample channels of -demo when the config has none. The
// webhook URL carries a sample key so the API's masking shows.
func Channels() []channels.Info {
	return []channels.Info{
		{ID: "telegram", Type: "telegram", Enabled: true, Events: []string{"raised", "worse"},
			Settings: map[string]any{"chat_id": "-1001234567890", "message_thread_id": 12}},
		{ID: "hooks", Type: "webhook", Enabled: true, Events: []string{"all"},
			Settings: map[string]any{"url": "https://hooks.example.net/webhook/panopticon?key=sample-key"}},
		{ID: "mqtt", Type: "mqtt", Enabled: true, Events: []string{"all"}, Settings: map[string]any{"prefix": "harbour"}},
		{ID: "vault", Type: "vault", Enabled: true, Events: []string{"all"}, TrackedOnly: true, Settings: map[string]any{}, Status: "ok"},
		{ID: "pager", Type: "webhook", Enabled: false, Events: []string{"raised"},
			Settings: map[string]any{"url": "https://pager.example.net/in"}},
	}
}

type demoMsg struct {
	pid      int64
	title    string
	kind     string
	status   string
	attempts int
	minsAgo  int
	err      string
	nextIn   int // minutes, pending only
}

const (
	p42 = "sw-attic unreachable"
	p41 = "kestrel sdb failing"
	p43 = "orion tank checksum errors"
	p38 = "ap-garden unreachable"
	p36 = "wren CPU temperature at 74 °C"
)

// outboxes are the sample messages per channel, newest first, and how many
// older sent messages each channel has on top of them.
var outboxes = map[string]struct {
	older int
	msgs  []demoMsg
}{
	"telegram": {older: 57, msgs: []demoMsg{
		{42, p42, "raised", "sent", 1, 12, "", 0},
		{43, p43, "raised", "sent", 1, 135, "", 0},
		{0, "Daily digest: Disk usage", "digest", "sent", 1, 60 * 26, "", 0},
		{38, p38, "raised", "sent", 2, 60 * 30, "", 0},
		{36, p36, "worse", "sent", 1, 60 * 74, "", 0},
		{36, p36, "raised", "sent", 1, 60 * 75, "", 0},
	}},
	"hooks": {older: 410, msgs: []demoMsg{
		{42, p42, "triage_started", "pending", 0, 11, "", 0},
		{42, p42, "folded", "pending", 0, 12, "", 0},
		{42, p42, "raised", "pending", 5, 12, "webhook: 503 Service Unavailable", 4},
		{41, p41, "decision", "sent", 1, 127, "", 0},
		{41, p41, "agent_note", "sent", 1, 134, "", 0},
		{41, p41, "raised", "sent", 1, 135, "", 0},
		{38, p38, "recovered", "sent", 1, 60 * 29, "", 0},
		{38, p38, "raised", "sent", 3, 60 * 30, "", 0},
		{36, p36, "raised", "failed", 20, 60 * 75, "webhook: dial tcp: i/o timeout", 0},
	}},
	"mqtt": {older: 1284, msgs: []demoMsg{
		{42, p42, "triage_started", "sent", 1, 11, "", 0},
		{42, p42, "folded", "sent", 1, 12, "", 0},
		{42, p42, "raised", "sent", 1, 12, "", 0},
		{41, p41, "decision", "sent", 1, 127, "", 0},
		{41, p41, "agent_note", "sent", 1, 134, "", 0},
		{41, p41, "raised", "sent", 1, 135, "", 0},
		{0, "Maintenance started: nimbus", "maintenance_started", "sent", 1, 60 * 20, "", 0},
		{38, p38, "recovered", "sent", 1, 60 * 29, "", 0},
	}},
	"vault": {older: 96, msgs: []demoMsg{
		{41, p41, "triage_started", "sent", 1, 298, "", 0},
		{41, p41, "agent_note", "sent", 1, 295, "", 0},
		{41, p41, "raised", "sent", 1, 300, "", 0},
		{41, p41, "tracked", "sent", 1, 300, "", 0},
		{43, p43, "decision", "sent", 1, 127, "", 0},
		{43, p43, "tracked", "sent", 2, 75, "", 0},
	}},
	"pager": {},
}

// ChannelOutbox is a sample channel's outbox state and newest messages.
func ChannelOutbox(id string, limit int) (channels.ChannelOutbox, bool) {
	ob, ok := outboxes[id]
	if !ok {
		return channels.ChannelOutbox{}, false
	}
	now := time.Now().UTC()
	out := channels.ChannelOutbox{Channel: id, Deliveries: []channels.ChannelDelivery{}}
	out.Counts.Sent = ob.older
	for i, m := range ob.msgs {
		created := now.Add(-time.Duration(m.minsAgo) * time.Minute)
		d := channels.ChannelDelivery{ID: int64(9000 - i), Source: "issue", IssueID: m.pid, Title: m.title, Kind: m.kind,
			Status: m.status, Attempts: m.attempts, Created: created, LastError: m.err}
		if m.pid == 0 {
			d.Source = "notice"
		}
		switch m.status {
		case "pending":
			out.Counts.Pending++
			d.NextAt = now.Add(time.Duration(m.nextIn) * time.Minute)
			if out.OldestPending.IsZero() || created.Before(out.OldestPending) {
				out.OldestPending = created
			}
		case "sent":
			out.Counts.Sent++
			d.Done = created.Add(time.Duration(m.attempts) * 30 * time.Second)
		case "failed":
			out.Counts.Failed++
			d.Done = created.Add(3 * time.Hour)
		}
		out.Deliveries = append(out.Deliveries, d)
	}
	sort.SliceStable(out.Deliveries, func(a, b int) bool { return out.Deliveries[a].Created.After(out.Deliveries[b].Created) })
	if limit < len(out.Deliveries) {
		out.Deliveries = out.Deliveries[:limit]
	}
	return out, true
}

// TestChannel answers a sample test send: the hooks webhook is failing, the
// disabled pager has no host, the others work. ok is false for an unknown id.
func TestChannel(id string) (err error, ok bool) {
	switch id {
	case "telegram", "mqtt", "vault":
		return nil, true
	case "hooks":
		return errors.New("webhook: 503 Service Unavailable"), true
	case "pager":
		return errors.New("webhook: dial tcp: lookup pager.example.net: no such host"), true
	}
	return nil, false
}
