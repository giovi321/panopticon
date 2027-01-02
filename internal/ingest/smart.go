package ingest

import (
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// The SMART self-test topics of the agent contract:
//
//	<base>/<node>/panopticon/smart/result/<component>  retained  one result per disk
//	<base>/<node>/panopticon/smart/state               retained  runner state, in memory only
//	<base>/<node>/panopticon/smart/event               live      run and test events, not stored

// SmartStore keeps results and queues their reviews. store.Store implements
// it.
type SmartStore interface {
	InsertSmartTest(t store.SmartTest) (id int64, inserted bool, err error)
	EnqueueReview(r store.SmartReview) (int64, error)
}

type wireSmartResult struct {
	V            int             `json:"v"`
	Run          string          `json:"run"`
	Component    string          `json:"component"`
	Device       string          `json:"device"`
	Serial       string          `json:"serial"`
	Groups       []string        `json:"groups"`
	Type         string          `json:"type"`
	Started      string          `json:"started"`
	Ended        string          `json:"ended"`
	Result       string          `json:"result"`
	Detail       string          `json:"detail"`
	LBAFirst     *int64          `json:"lba_first_error"`
	PowerOnHours int64           `json:"power_on_hours"`
	Retries      int             `json:"retries"`
	ReportLost   bool            `json:"report_lost"`
	ExitBits     int             `json:"smartctl_exit_bits"`
	Smartctl     json.RawMessage `json:"smartctl"`
	Arrays       json.RawMessage `json:"arrays"`
}

type wireSmartState struct {
	V       int    `json:"v"`
	Enabled bool   `json:"enabled"`
	NextRun string `json:"next_run"`
	Run     *struct {
		ID    string `json:"id"`
		State string `json:"state"`
		Disks []struct {
			Component string `json:"component"`
			State     string `json:"state"`
			Progress  int    `json:"progress"`
			Reason    string `json:"reason"`
			Result    string `json:"result"`
		} `json:"disks"`
	} `json:"run"`
	LastError json.RawMessage `json:"last_error"`
	At        string          `json:"at"`
}

type wireSmartEvent struct {
	V         int             `json:"v"`
	Event     string          `json:"event"`
	At        string          `json:"at"`
	Run       string          `json:"run"`
	Component string          `json:"component"`
	Device    string          `json:"device"`
	Type      string          `json:"type"`
	Reason    string          `json:"reason"`
	Result    string          `json:"result"`
	Stage     string          `json:"stage"`
	Command   string          `json:"command"`
	Exit      *int            `json:"exit"`
	Stderr    string          `json:"stderr"`
	Disks     json.RawMessage `json:"disks"`
}

// maxSmartPayload bounds a result payload: the agent caps it at 64 KiB.
const maxSmartPayload = 256 << 10

var smartResults = map[string]bool{"passed": true, "failed": true, "aborted": true, "timeout": true, "skipped": true, "error": true}

// smartReviewed says whether a stored result is reviewed: a long test that
// passed or failed, or a failed test of any type. A result whose report the
// agent lost is not: there is nothing for a review to read.
func smartReviewed(typ, result string, reportLost bool) bool {
	if reportLost {
		return false
	}
	return result == "failed" || (typ == "long" && result == "passed")
}

func (s *ServerStatus) handleSmart(node, topic string, payload []byte, retained bool) {
	switch {
	case strings.HasPrefix(topic, "result/"):
		s.smartResult(node, strings.TrimPrefix(topic, "result/"), payload)
	case topic == "state":
		s.smartState(node, payload)
	case topic == "event":
		s.smartEvent(node, payload, retained)
	}
}

func (s *ServerStatus) smartResult(node, component string, payload []byte) {
	var r wireSmartResult
	drop := func(reason string) {
		if s.Log != nil {
			s.Log.Warn("smart result dropped", "node", node, "component", component, "reason", reason, "bytes", len(payload))
		}
	}
	if len(payload) == 0 {
		return // a cleared retained topic
	}
	if len(payload) > maxSmartPayload {
		drop("too large")
		return
	}
	if err := json.Unmarshal(payload, &r); err != nil {
		drop("not JSON")
		return
	}
	if r.V < 1 || r.V > ContractVersion {
		return
	}
	if r.Component == "" {
		r.Component = component
	}
	started, ended := parseTime(r.Started), parseTime(r.Ended)
	// A disk whose test never started (skipped, or an error before the
	// start) has no start time. Its end time stands in, so the result is kept
	// and a replay still matches it.
	if started.IsZero() && (r.Result == "skipped" || r.Result == "error") {
		started = ended
	}
	switch {
	case r.Component == "":
		drop("no component")
		return
	case r.Type == "":
		drop("no type")
		return
	case started.IsZero():
		drop("no start time")
		return
	case !smartResults[r.Result]:
		drop("unknown result " + truncate(r.Result, 40))
		return
	}
	if ended.IsZero() {
		ended = started
	}
	if s.Smart == nil {
		return
	}
	var kept []byte
	if !r.ReportLost {
		m := map[string]any{"smartctl": orNull(r.Smartctl), "arrays": orNull(r.Arrays)}
		if r.ExitBits > 0 {
			m["smartctl_exit_bits"] = r.ExitBits
		}
		kept, _ = json.Marshal(m)
	}
	t := store.SmartTest{
		Node: node, Component: r.Component, Serial: r.Serial, Device: r.Device, Groups: r.Groups, Type: r.Type, RunID: r.Run,
		StartedAt: started, EndedAt: ended, Result: r.Result, Detail: truncate(r.Detail, 500), LBAFirstError: r.LBAFirst,
		PowerOnHours: r.PowerOnHours, Retries: r.Retries, ReportLost: r.ReportLost, Payload: kept, ReceivedAt: s.Now(),
	}
	id, _, err := s.Smart.InsertSmartTest(t)
	if err != nil {
		if s.Log != nil {
			s.Log.Warn("smart result not stored", "node", node, "component", r.Component, "err", err)
		}
		return
	}
	// The review is queued for a replay too: EnqueueReview is idempotent on
	// the test, so a review lost between the insert and the enqueue is
	// queued by the next replay and never twice.
	if !smartReviewed(r.Type, r.Result, r.ReportLost) {
		return
	}
	if _, err := s.Smart.EnqueueReview(store.SmartReview{TestID: &id, Node: node, Component: r.Component, Trigger: "test", CreatedAt: s.Now()}); err != nil && s.Log != nil {
		s.Log.Warn("smart review not queued", "node", node, "component", r.Component, "err", err)
	}
}

func orNull(m json.RawMessage) json.RawMessage {
	if len(m) == 0 {
		return json.RawMessage("null")
	}
	return m
}

func (s *ServerStatus) smartState(node string, payload []byte) {
	var w wireSmartState
	if len(payload) == 0 {
		s.State.ClearSmartState(node)
		return
	}
	if !decodeV(payload, &w, func() int { return w.V }) {
		return
	}
	v := state.RunView{Enabled: w.Enabled, NextRun: w.NextRun, LastError: smartErrorText(w.LastError), At: parseTime(w.At)}
	if w.Run != nil {
		v.RunID, v.RunState = w.Run.ID, w.Run.State
		for _, d := range w.Run.Disks {
			v.Disks = append(v.Disks, state.SmartDisk{Component: d.Component, State: d.State, Progress: d.Progress, Reason: truncate(d.Reason, 200), Result: d.Result})
		}
	}
	s.State.EnsureNode(node, "host", SourceServerStatus)
	s.State.SetSmartState(node, v)
}

// smartErrorText reads last_error, which is null, a string or an object with
// a message.
func smartErrorText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return truncate(str, 500)
	}
	var obj struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Message != "" {
		return truncate(obj.Message, 500)
	}
	return truncate(string(raw), 500)
}

func (s *ServerStatus) smartEvent(node string, payload []byte, retained bool) {
	// A retained event is a publisher replaying the past.
	var e wireSmartEvent
	if retained || !decodeV(payload, &e, func() int { return e.V }) {
		return
	}
	ev := state.SmartEvent{Event: e.Event, At: parseTime(e.At), Run: e.Run, Component: e.Component, Device: e.Device,
		Type: e.Type, Reason: truncate(e.Reason, 200), Result: e.Result}
	if e.Event == "runner_error" {
		stderr := truncateBytes(e.Stderr, 1000)
		ev.Message = truncate(strings.TrimSuffix(e.Stage+": "+stderr, ": "), 500)
		if s.Log != nil {
			s.Log.Warn("smart runner error", "node", node, "run", e.Run, "stage", e.Stage, "component", e.Component,
				"command", truncate(e.Command, 200), "exit", e.Exit, "stderr", stderr)
		}
	}
	if len(e.Disks) > 0 {
		var list []string
		if json.Unmarshal(e.Disks, &list) != nil {
			var objs []struct {
				Component string `json:"component"`
			}
			if json.Unmarshal(e.Disks, &objs) == nil {
				for _, o := range objs {
					list = append(list, o.Component)
				}
			}
		}
		ev.Disks = list
	}
	if s.Log != nil && e.Event != "runner_error" {
		s.Log.Info("smart event", "node", node, "event", e.Event, "run", e.Run, "component", e.Component, "result", e.Result, "reason", ev.Reason)
	}
	if ev.At.IsZero() || ev.At.After(s.Now().Add(time.Minute)) {
		ev.At = s.Now()
	}
	s.State.EnsureNode(node, "host", SourceServerStatus)
	s.State.ApplySmartEvent(node, ev)
}

// truncateBytes cuts s to at most n bytes without splitting a character.
func truncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
