// Package maint keeps the maintenance windows (PLAN A5). Inside a window
// issues are recorded as always, but the paging channels do not get the
// events of issues on nodes in the window's scope. A notice goes out when
// a window starts, and a summary when it ends: what opened, what is still
// open and what recovered inside it.
package maint

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
)

// Window sources.
const (
	SourceAPI    = "api"
	SourceSwitch = "switch"
	// SourceAgent is a window opened by a server-status agent's
	// maintenance request (server-status maintenance on).
	SourceAgent = "agent"
)

// Window states, computed from the clock.
const (
	StateScheduled = "scheduled"
	StateActive    = "active"
	StateEnded     = "ended"
)

// Notice kinds, the same strings as in internal/channels.
const (
	KindStarted = "maintenance_started"
	KindSummary = "maintenance_summary"
)

// MaxLength is the longest window.
const MaxLength = 30 * 24 * time.Hour

// DefaultSwitchFor is how long a window opened by the switch lasts after
// the last "on", as Home Assistant turns its switch off after 2 h.
const DefaultSwitchFor = 2 * time.Hour

// Window is one maintenance window.
type Window struct {
	ID        int64     `json:"id"`
	Scope     string    `json:"scope"`
	From      time.Time `json:"from"`
	Until     time.Time `json:"until"`
	EndedAt   time.Time `json:"endedAt,omitzero"`
	Reason    string    `json:"reason"`
	CreatedBy string    `json:"createdBy"`
	Source    string    `json:"source"`
	Created   time.Time `json:"created"`
	// State is scheduled, active or ended, at the time of the answer.
	State string `json:"state"`

	Started    bool `json:"-"` // the start notice was queued
	Summarized bool `json:"-"` // the summary was queued, or none is due
}

// End is when the window ends: its until, or earlier when ended early.
func (w Window) End() time.Time {
	if !w.EndedAt.IsZero() && w.EndedAt.Before(w.Until) {
		return w.EndedAt
	}
	return w.Until
}

// ActiveAt reports whether t lies inside the window.
func (w Window) ActiveAt(t time.Time) bool { return !t.Before(w.From) && t.Before(w.End()) }

func (w Window) stateAt(now time.Time) string {
	switch {
	case now.Before(w.From) && w.From.Before(w.End()):
		return StateScheduled
	case w.ActiveAt(now):
		return StateActive
	}
	return StateEnded
}

// Repo is what the windows need from the store.
type Repo interface {
	Windows() ([]Window, error)
	InsertWindow(Window) (Window, error)
	UpdateWindow(Window) error
	// IssuesTouching lists the issues open at some time in [from, to),
	// with their children.
	IssuesTouching(from, to time.Time) ([]engine.Issue, error)
}

// Notifier queues a notice for every paging channel. The outbox implements
// it.
type Notifier interface {
	Notice(kind, title, body, ref string) error
}

// Manager owns the windows.
type Manager struct {
	repo   Repo
	st     *state.State
	now    func() time.Time
	log    *slog.Logger
	notify Notifier
	// zone and switchFor change at run time (SetZone, SetSwitchFor).
	zone      atomic.Pointer[time.Location]
	switchFor atomic.Int64

	mu      sync.Mutex
	windows map[int64]*Window
	subs    map[chan struct{}]struct{}
}

// New builds a manager; notify may be nil (no channels), zone nil means UTC.
func New(repo Repo, st *state.State, now func() time.Time, notify Notifier, zone *time.Location, switchFor time.Duration, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	if zone == nil {
		zone = time.UTC
	}
	if switchFor <= 0 {
		switchFor = DefaultSwitchFor
	}
	m := &Manager{repo: repo, st: st, now: now, log: log, notify: notify,
		windows: map[int64]*Window{}, subs: map[chan struct{}]struct{}{}}
	m.zone.Store(zone)
	m.switchFor.Store(int64(switchFor))
	return m
}

// SetZone sets the time zone of the times in notices; nil means UTC.
func (m *Manager) SetZone(loc *time.Location) {
	if loc == nil {
		loc = time.UTC
	}
	m.zone.Store(loc)
}

// Zone is the time zone of the times in notices.
func (m *Manager) Zone() *time.Location { return m.zone.Load() }

// SetSwitchFor sets how long a window opened by the switch lasts. A value
// below one minute keeps the one in force. Windows already open keep their
// end.
func (m *Manager) SetSwitchFor(d time.Duration) {
	if d >= time.Minute {
		m.switchFor.Store(int64(d))
	}
}

func (m *Manager) switchDuration() time.Duration { return time.Duration(m.switchFor.Load()) }

// SetNotifier sets where notices go. Call it before Run.
func (m *Manager) SetNotifier(n Notifier) { m.notify = n }

// Load reads the windows from the store.
func (m *Manager) Load() error {
	ws, err := m.repo.Windows()
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range ws {
		w := ws[i]
		m.windows[w.ID] = &w
	}
	return nil
}

// Subscribe returns a channel signalled after a window changes.
func (m *Manager) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	m.mu.Lock()
	m.subs[ch] = struct{}{}
	m.mu.Unlock()
	return ch, func() {
		m.mu.Lock()
		delete(m.subs, ch)
		m.mu.Unlock()
	}
}

func (m *Manager) notifyLocked() {
	for ch := range m.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Scope is a parsed scope selector.
type Scope struct {
	Type  string // all, node, kind, tag
	Value string
}

// ParseScope reads "all", "node:<glob>", "kind:<kind>" or "tag:<tag>".
func ParseScope(s string) (Scope, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "all" {
		return Scope{Type: "all"}, nil
	}
	typ, val, ok := strings.Cut(s, ":")
	if !ok || val == "" || len(val) > 200 || strings.ContainsAny(val, " \t\n") {
		return Scope{}, fmt.Errorf("scope %q: must be all, node:<glob>, kind:<kind> or tag:<tag>", s)
	}
	switch typ {
	case "node", "kind", "tag":
		return Scope{Type: typ, Value: val}, nil
	}
	return Scope{}, fmt.Errorf("scope %q: must be all, node:<glob>, kind:<kind> or tag:<tag>", s)
}

func (sc Scope) String() string {
	if sc.Type == "all" {
		return "all"
	}
	return sc.Type + ":" + sc.Value
}

// Matches reports whether a node falls in the scope. A node the state does
// not know matches only all and a node glob.
func (sc Scope) Matches(node string, st *state.State) bool {
	switch sc.Type {
	case "all":
		return true
	case "node":
		return engine.Glob(sc.Value, node)
	}
	if st == nil {
		return false
	}
	n, ok := st.Node(node)
	if !ok {
		return false
	}
	if sc.Type == "kind" {
		return n.Kind == sc.Value
	}
	for _, t := range n.Tags {
		if t == sc.Value {
			return true
		}
	}
	return false
}

// Muted reports whether a window holds paging for node at time at.
func (m *Manager) Muted(node string, at time.Time) bool {
	m.mu.Lock()
	ws := make([]Window, 0, len(m.windows))
	for _, w := range m.windows {
		if w.ActiveAt(at) {
			ws = append(ws, *w)
		}
	}
	m.mu.Unlock()
	for _, w := range ws {
		if w.covers(node, m.st) {
			return true
		}
	}
	return false
}

// covers reports whether the window's scope takes in node. The node of an
// agent window is a literal id, never a glob: an id with glob characters
// must not reach other nodes.
func (w Window) covers(node string, st *state.State) bool {
	sc, err := ParseScope(w.Scope)
	if err != nil {
		return false
	}
	if w.Source == SourceAgent && sc.Type == "node" {
		return sc.Value == node
	}
	return sc.Matches(node, st)
}

// AnyActive reports whether any window is active at time at, whatever its
// scope. The stack light's white lamp shows it for the estate.
func (m *Manager) AnyActive(at time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, w := range m.windows {
		if w.ActiveAt(at) {
			return true
		}
	}
	return false
}

// List returns the windows newest first, with their state now. With
// activeOnly, only scheduled and active ones.
func (m *Manager) List(activeOnly bool) []Window {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Window{}
	for _, w := range m.windows {
		c := *w
		c.State = c.stateAt(now)
		if activeOnly && c.State == StateEnded {
			continue
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out
}

// Get returns one window.
func (m *Manager) Get(id int64) (Window, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.windows[id]
	if !ok {
		return Window{}, fmt.Errorf("%w: maintenance window %d", engine.ErrNotFound, id)
	}
	c := *w
	c.State = c.stateAt(m.now())
	return c, nil
}

// Input is a window to create or the fields to change.
type Input struct {
	Scope    *string `json:"scope"`
	From     *string `json:"from"`
	Until    *string `json:"until"`
	Duration *string `json:"duration"`
	Reason   *string `json:"reason"`
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", engine.ErrInvalid, fmt.Sprintf(format, a...))
}

func parseTime(field, s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, invalid("%s must be an RFC 3339 time, for example 2026-12-08T14:00:00Z", field)
	}
	return t.UTC(), nil
}

// apply sets the fields of in on w. Until and duration are exclusive;
// duration counts from the (new) from.
func apply(w *Window, in Input, now time.Time, creating bool) error {
	if in.Scope != nil {
		sc, err := ParseScope(*in.Scope)
		if err != nil {
			return invalid("%s", err)
		}
		w.Scope = sc.String()
	}
	if in.From != nil {
		if !creating && !now.Before(w.From) {
			return invalid("from: the window has started; only until and reason can change")
		}
		t, err := parseTime("from", *in.From)
		if err != nil {
			return err
		}
		if t.Before(now.Add(-5 * time.Minute)) {
			return invalid("from must not be more than 5 minutes in the past")
		}
		if t.Before(now) {
			t = now
		}
		w.From = t
	}
	if in.Until != nil && in.Duration != nil {
		return invalid("send until or duration, not both")
	}
	if in.Until != nil {
		t, err := parseTime("until", *in.Until)
		if err != nil {
			return err
		}
		w.Until = t
	}
	if in.Duration != nil {
		d, err := time.ParseDuration(*in.Duration)
		if err != nil || d <= 0 {
			return invalid("duration %q: a positive duration such as 90m or 2h", *in.Duration)
		}
		w.Until = w.From.Add(d)
	}
	if in.Reason != nil {
		r := strings.TrimSpace(*in.Reason)
		if len(r) > 500 {
			return invalid("reason: at most 500 characters")
		}
		w.Reason = r
	}
	if w.Until.IsZero() {
		return invalid("until or duration is required")
	}
	if !w.Until.After(w.From) {
		return invalid("until must be after from")
	}
	if !w.Until.After(now) {
		return invalid("until must be in the future; to end a window now, DELETE it")
	}
	if w.Until.Sub(w.From) > MaxLength {
		return invalid("a window lasts at most 30 days")
	}
	return nil
}

// Create opens a window. who is the signed-in user.
func (m *Manager) Create(in Input, who string) (Window, error) {
	now := m.now()
	w := Window{Scope: "all", From: now, CreatedBy: who, Source: SourceAPI, Created: now}
	if err := apply(&w, in, now, true); err != nil {
		return Window{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	saved, err := m.repo.InsertWindow(w)
	if err != nil {
		return Window{}, err
	}
	m.windows[saved.ID] = &saved
	m.notifyLocked()
	out := saved
	out.State = out.stateAt(now)
	return out, nil
}

// Patch changes a window that has not ended: until (or duration), reason,
// scope, and from while it has not started.
func (m *Manager) Patch(id int64, in Input) (Window, error) {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.windows[id]
	if !ok {
		return Window{}, fmt.Errorf("%w: maintenance window %d", engine.ErrNotFound, id)
	}
	if cur.stateAt(now) == StateEnded {
		return Window{}, fmt.Errorf("%w: maintenance window %d has ended", engine.ErrConflict, id)
	}
	if cur.Source == SourceAgent && in.Scope != nil {
		return Window{}, invalid("an agent window's scope is its node")
	}
	w := *cur
	if err := apply(&w, in, now, false); err != nil {
		return Window{}, err
	}
	if err := m.repo.UpdateWindow(w); err != nil {
		return Window{}, err
	}
	*cur = w
	m.notifyLocked()
	w.State = w.stateAt(now)
	return w, nil
}

// End ends a window now. A window that has not started yet is dropped
// without notices.
func (m *Manager) End(id int64) (Window, error) {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.windows[id]
	if !ok {
		return Window{}, fmt.Errorf("%w: maintenance window %d", engine.ErrNotFound, id)
	}
	if cur.stateAt(now) == StateEnded {
		return Window{}, fmt.Errorf("%w: maintenance window %d has ended", engine.ErrConflict, id)
	}
	w := *cur
	w.EndedAt = now
	if err := m.repo.UpdateWindow(w); err != nil {
		return Window{}, err
	}
	*cur = w
	m.notifyLocked()
	w.State = w.stateAt(now)
	return w, nil
}

// Switch is the Home Assistant trigger (input_boolean.homelab_maintenance
// through a rest_command). On opens an "all" window for the switch
// duration, or, when the switch already has one open, moves its end to the
// switch duration from now, so the repeated "on" Home Assistant sends keep
// it open. Off ends every window the switch opened; windows opened through
// the API are left alone. It returns the windows it touched and whether it
// created one.
func (m *Manager) Switch(on bool, reason, who string) ([]Window, bool, error) {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	var open []*Window
	for _, w := range m.windows {
		if w.Source == SourceSwitch && w.stateAt(now) != StateEnded {
			open = append(open, w)
		}
	}
	sort.Slice(open, func(i, j int) bool { return open[i].ID < open[j].ID })
	reason = strings.TrimSpace(reason)
	if len(reason) > 500 {
		return nil, false, invalid("reason: at most 500 characters")
	}
	out := []Window{}
	if !on {
		for _, cur := range open {
			w := *cur
			w.EndedAt = now
			if err := m.repo.UpdateWindow(w); err != nil {
				return nil, false, err
			}
			*cur = w
			w.State = w.stateAt(now)
			out = append(out, w)
		}
		if len(out) > 0 {
			m.notifyLocked()
		}
		return out, false, nil
	}
	until := now.Add(m.switchDuration())
	if len(open) > 0 {
		cur := open[0]
		w := *cur
		if until.After(w.Until) {
			w.Until = until
		}
		if reason != "" {
			w.Reason = reason
		}
		if err := m.repo.UpdateWindow(w); err != nil {
			return nil, false, err
		}
		*cur = w
		m.notifyLocked()
		w.State = w.stateAt(now)
		return append(out, w), false, nil
	}
	if reason == "" {
		reason = "maintenance switch"
	}
	w := Window{Scope: "all", From: now, Until: until, Reason: reason, CreatedBy: who, Source: SourceSwitch, Created: now}
	saved, err := m.repo.InsertWindow(w)
	if err != nil {
		return nil, false, err
	}
	m.windows[saved.ID] = &saved
	m.notifyLocked()
	saved.State = saved.stateAt(now)
	return append(out, saved), true, nil
}

// Tick queues the start notice of every window that has started and the
// summary of every window that has ended. Flags in the store keep a restart
// from sending either twice.
func (m *Manager) Tick() error {
	if err := m.syncAgents(); err != nil {
		return err
	}
	now := m.now()
	m.mu.Lock()
	var due []Window
	for _, w := range m.windows {
		if !w.Summarized {
			due = append(due, *w)
		}
	}
	m.mu.Unlock()
	sort.Slice(due, func(i, j int) bool { return due[i].ID < due[j].ID })
	for _, w := range due {
		end := w.End()
		changed := false
		if !w.Started && w.ActiveAt(now) {
			if err := m.send(KindStarted, m.startTitle(w), m.startBody(w), w.ID); err != nil {
				return err
			}
			w.Started, changed = true, true
		}
		if !now.Before(end) {
			if w.From.Before(end) {
				title, body, err := m.summary(w)
				if err != nil {
					return err
				}
				if err := m.send(KindSummary, title, body, w.ID); err != nil {
					return err
				}
			}
			w.Started, w.Summarized, changed = true, true, true
		}
		if !changed {
			continue
		}
		if err := m.repo.UpdateWindow(w); err != nil {
			return err
		}
		m.mu.Lock()
		if cur, ok := m.windows[w.ID]; ok {
			cur.Started, cur.Summarized = w.Started, w.Summarized
		}
		m.mu.Unlock()
	}
	return nil
}

func (m *Manager) send(kind, title, body string, id int64) error {
	if m.notify == nil {
		return nil
	}
	return m.notify.Notice(kind, title, body, fmt.Sprintf("maintenance:%d", id))
}

// Run ticks every 15 s and after every change until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	ch, cancel := m.Subscribe()
	defer cancel()
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		if err := m.Tick(); err != nil {
			m.log.Error("maintenance tick", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-ch:
		}
	}
}

func (m *Manager) clock(t time.Time) string { return t.In(m.Zone()).Format("Mon 2 Jan 15:04") }

func (m *Manager) startTitle(w Window) string {
	return fmt.Sprintf("Maintenance started: %s until %s", w.Scope, m.clock(w.Until))
}

func (m *Manager) startBody(w Window) string {
	var b strings.Builder
	if w.Reason != "" {
		fmt.Fprintf(&b, "Reason: %s\n", w.Reason)
	}
	b.WriteString("Paging for issues in this scope is held. A summary follows when the window ends.")
	return b.String()
}

func dur(d time.Duration) string {
	d = d.Round(time.Minute)
	h, mnt := int(d.Hours()), int(d.Minutes())%60
	switch {
	case h == 0:
		return fmt.Sprintf("%d min", mnt)
	case mnt == 0:
		return fmt.Sprintf("%d h", h)
	}
	return fmt.Sprintf("%d h %d min", h, mnt)
}

const maxSummaryLines = 50

// summary lists, for the issues on nodes in scope: those opened inside
// the window, those of them still open at its end, and those that
// recovered inside it.
func (m *Manager) summary(w Window) (string, string, error) {
	end := w.End()
	ps, err := m.repo.IssuesTouching(w.From, end)
	if err != nil {
		return "", "", err
	}
	var opened, still, recovered []engine.Issue
	for _, p := range ps {
		if !w.covers(p.Node, m.st) {
			continue
		}
		in := w.ActiveAt(p.Opened)
		resolvedIn := !p.Resolved.IsZero() && w.ActiveAt(p.Resolved)
		if in {
			opened = append(opened, p)
			if p.Resolved.IsZero() || !p.Resolved.Before(end) {
				still = append(still, p)
			}
		}
		if resolvedIn {
			recovered = append(recovered, p)
		}
	}
	early := ""
	if !w.EndedAt.IsZero() && w.EndedAt.Before(w.Until) {
		early = ", ended early"
	}
	title := fmt.Sprintf("Maintenance ended: %s, %s to %s (%s%s)", w.Scope, m.clock(w.From),
		w.End().In(m.Zone()).Format("15:04"), dur(end.Sub(w.From)), early)
	var b strings.Builder
	if w.Reason != "" {
		fmt.Fprintf(&b, "Reason: %s\n", w.Reason)
	}
	if len(opened) == 0 && len(recovered) == 0 {
		b.WriteString("Nothing opened or recovered in scope.")
		return title, b.String(), nil
	}
	section := func(name string, list []engine.Issue, line func(engine.Issue) string) {
		fmt.Fprintf(&b, "%s: %d\n", name, len(list))
		for i, p := range list {
			if i == maxSummaryLines {
				fmt.Fprintf(&b, "- ... and %d more\n", len(list)-maxSummaryLines)
				break
			}
			b.WriteString("- " + line(p) + "\n")
		}
	}
	base := func(p engine.Issue) string {
		s := fmt.Sprintf("%s %s", engine.LocalRef(p.ID), p.Title)
		if len(p.Children) > 0 {
			s += " (folded: " + strings.Join(p.Children, ", ") + ")"
		}
		return s
	}
	section("Opened", opened, func(p engine.Issue) string {
		s := base(p) + ", opened " + p.Opened.In(m.Zone()).Format("15:04")
		if !p.Resolved.IsZero() && p.Resolved.Before(end) {
			s += ", recovered " + p.Resolved.In(m.Zone()).Format("15:04")
		}
		return s
	})
	section("Still open", still, base)
	section("Recovered", recovered, func(p engine.Issue) string {
		return base(p) + ", recovered " + p.Resolved.In(m.Zone()).Format("15:04")
	})
	return title, strings.TrimRight(b.String(), "\n"), nil
}

// syncAgents turns the agents' maintenance requests into windows: one
// window with scope node:<node> and source agent per request, until the
// request's end or, without one, for the switch duration, moved along while
// the request stays. A window whose request went off or disappeared ends.
func (m *Manager) syncAgents() error {
	if m.st == nil {
		return nil
	}
	reqs := m.st.AgentMaintenanceRequests()
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	open := map[string]*Window{}
	for _, w := range m.windows {
		if w.Source != SourceAgent || w.stateAt(now) == StateEnded {
			continue
		}
		node := strings.TrimPrefix(w.Scope, "node:")
		if cur, ok := open[node]; !ok || w.ID > cur.ID {
			open[node] = w
		}
	}
	changed := false
	nodes := make([]string, 0, len(reqs))
	for node := range reqs {
		nodes = append(nodes, node)
	}
	sort.Strings(nodes)
	for _, node := range nodes {
		if state.HasGlobChars(node) {
			continue
		}
		req := reqs[node]
		until := req.Until
		if until.IsZero() {
			until = now.Add(m.switchDuration())
		}
		if until.Sub(now) > MaxLength {
			until = now.Add(MaxLength)
		}
		reason := strings.TrimSpace(req.Reason)
		if len(reason) > 500 {
			reason = reason[:500]
		}
		if reason == "" {
			reason = "server-status maintenance on"
		}
		if cur, ok := open[node]; ok {
			delete(open, node)
			w := *cur
			if req.Until.IsZero() {
				// Open-ended: keep at least half the switch duration ahead.
				if w.Until.Sub(now) >= m.switchDuration()/2 {
					continue
				}
			} else if w.Until.Equal(until) {
				continue
			}
			w.Until, w.Reason = until, reason
			if err := m.repo.UpdateWindow(w); err != nil {
				return err
			}
			*cur = w
			changed = true
			continue
		}
		w := Window{Scope: "node:" + node, From: now, Until: until, Reason: reason, CreatedBy: "agent:" + node,
			Source: SourceAgent, Created: now}
		saved, err := m.repo.InsertWindow(w)
		if err != nil {
			return err
		}
		m.windows[saved.ID] = &saved
		changed = true
	}
	for _, cur := range open {
		w := *cur
		w.EndedAt = now
		if err := m.repo.UpdateWindow(w); err != nil {
			return err
		}
		*cur = w
		changed = true
	}
	if changed {
		m.notifyLocked()
	}
	return nil
}
