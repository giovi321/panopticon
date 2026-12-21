package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/disks"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// SmartData is what the SMART endpoints read: the stored tests and reviews.
type SmartData interface {
	SmartTests(store.SmartTestFilter) ([]store.SmartTest, error)
	SmartReviews(component string, limit int) ([]store.SmartReview, error)
	LatestReview(component string) (store.SmartReview, bool, error)
}

// SmartReviewer queues a manual review of a disk and returns its id.
type SmartReviewer interface {
	Manual(component, actor string) (int64, error)
}

// MinSmartAgent is the first agent version with the scheduled self-tests.
const MinSmartAgent = "1.7.0"

// DefaultAgentConfigPath is where the snippet says the config file is when
// the agent did not publish its own path.
const DefaultAgentConfigPath = "/etc/server-status/config.yaml"

const (
	setupUpdate   = "update"
	setupSnippet  = "snippet"
	setupOff      = "panopticon_off"
	maxRunScan    = 500
	defaultTests  = 50
	maxTests      = 500
	defaultReview = 20
	maxReviews    = 200
)

func (s *Server) noSmart(w http.ResponseWriter) bool {
	if s.Smart == nil {
		writeJSONCode(w, http.StatusServiceUnavailable, map[string]string{"error": "SMART diagnostics are off"})
		return true
	}
	return false
}

// versionAtLeast compares dotted numeric versions ("v1.7.0", "1.7.0-rc1");
// an empty or unparsable version is older than anything.
func versionAtLeast(have, min string) bool {
	parse := func(v string) ([]int, bool) {
		v = strings.TrimPrefix(strings.TrimSpace(v), "v")
		if i := strings.IndexAny(v, "-+ "); i >= 0 {
			v = v[:i]
		}
		var out []int
		for _, p := range strings.Split(v, ".") {
			n, err := strconv.Atoi(p)
			if err != nil {
				return nil, false
			}
			out = append(out, n)
		}
		return out, len(out) > 0
	}
	h, ok := parse(have)
	if !ok {
		return false
	}
	m, _ := parse(min)
	for i := 0; i < len(m); i++ {
		hv := 0
		if i < len(h) {
			hv = h[i]
		}
		if hv != m[i] {
			return hv > m[i]
		}
	}
	return true
}

// smartSchedule is the schedule of a host's tests as its agent published it.
type smartSchedule struct {
	Enabled *bool    `json:"enabled,omitempty"`
	Type    string   `json:"type,omitempty"`
	Every   string   `json:"every,omitempty"`
	Day     any      `json:"day,omitempty"`
	Window  string   `json:"window,omitempty"`
	Disks   string   `json:"disks,omitempty"`
	Arrays  []string `json:"arrays,omitempty"`
}

func parseSchedule(block json.RawMessage) *smartSchedule {
	if len(bytes.TrimSpace(block)) == 0 {
		return nil
	}
	var b struct {
		Enabled  *bool           `json:"enabled"`
		Type     string          `json:"type"`
		Schedule json.RawMessage `json:"schedule"`
		Disks    string          `json:"disks"`
		Arrays   []string        `json:"arrays"`
	}
	if json.Unmarshal(block, &b) != nil {
		return nil
	}
	out := &smartSchedule{Enabled: b.Enabled, Type: b.Type, Disks: b.Disks, Arrays: b.Arrays}
	var obj struct {
		Every  string `json:"every"`
		Day    any    `json:"day"`
		Window string `json:"window"`
	}
	if json.Unmarshal(b.Schedule, &obj) == nil {
		out.Every, out.Day, out.Window = obj.Every, obj.Day, obj.Window
	} else {
		var word string
		if json.Unmarshal(b.Schedule, &word) == nil {
			out.Every = word
		}
	}
	return out
}

// publishedConfig reads the agent_configs payload of a node: the smart_tests
// block and the config file path.
func (s *Server) publishedConfig(node string) (block json.RawMessage, path string) {
	c, ok := s.State.AgentConfigOf(node)
	if !ok {
		return nil, ""
	}
	var p struct {
		ConfigPath string `json:"config_path"`
		Config     struct {
			SmartTests json.RawMessage `json:"smart_tests"`
		} `json:"config"`
	}
	if json.Unmarshal(c.Payload, &p) != nil {
		return nil, ""
	}
	return p.Config.SmartTests, p.ConfigPath
}

type smartLastRun struct {
	RunID     string         `json:"runId,omitempty"`
	StartedAt *time.Time     `json:"startedAt,omitempty"`
	EndedAt   *time.Time     `json:"endedAt,omitempty"`
	Counts    map[string]int `json:"counts"`
}

type smartGroup struct {
	Name           string `json:"name"`
	FirstCycleDone bool   `json:"firstCycleDone"`
}

type smartSetup struct {
	// Reason is "update" (agent older than MinSmartAgent), "snippet" (new
	// enough but not running tests: Snippet and ConfigPath say what to add)
	// or "panopticon_off" (no manifest); empty for a host that runs tests.
	Reason     string `json:"reason,omitempty"`
	Version    string `json:"version,omitempty"`
	Snippet    string `json:"snippet,omitempty"`
	ConfigPath string `json:"configPath,omitempty"`
}

type smartHostRow struct {
	Node         string         `json:"node"`
	Name         string         `json:"name,omitempty"`
	AgentVersion string         `json:"agentVersion,omitempty"`
	Feature      bool           `json:"feature"`
	Schedule     *smartSchedule `json:"schedule,omitempty"`
	LastRun      *smartLastRun  `json:"lastRun,omitempty"`
	NextRun      string         `json:"nextRun,omitempty"`
	Run          *state.RunView `json:"run,omitempty"`
	LastError    string         `json:"lastError,omitempty"`
	Groups       []smartGroup   `json:"groups"`
	Setup        smartSetup     `json:"setup"`
	Disks        int            `json:"diskCount"`
}

type smartHostsAnswer struct {
	Hosts []smartHostRow `json:"hosts"`
	// LeftOut counts the host nodes (not gone) that report no disk and are not listed.
	LeftOut int `json:"leftOut"`
}

// GET /api/smart/hosts is the Settings section: one row per host that
// reports a disk-* component.
func (s *Server) smartHosts(w http.ResponseWriter, r *http.Request) {
	if s.noSmart(w) {
		return
	}
	byHost := map[string][]disks.Row{}
	for _, d := range disks.Collect(s.State, "") {
		byHost[d.Host] = append(byHost[d.Host], d)
	}
	var chains func(host, comp string) []disks.Chain
	if s.Storage != nil {
		chains = s.Storage.ChainsAll()
	}
	names := make([]string, 0, len(byHost))
	for n := range byHost {
		names = append(names, n)
	}
	sort.Strings(names)
	out := smartHostsAnswer{Hosts: []smartHostRow{}}
	for _, node := range names {
		row, err := s.smartHostRow(node, byHost[node], chains)
		if err != nil {
			writeJSONCode(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		out.Hosts = append(out.Hosts, row)
	}
	for _, n := range s.State.Nodes() {
		if _, listed := byHost[n.ID]; !listed && n.Kind == "host" && n.GoneSince.IsZero() {
			out.LeftOut++
		}
	}
	writeJSON(w, out)
}

func (s *Server) smartHostRow(node string, rows []disks.Row, chains func(host, comp string) []disks.Chain) (smartHostRow, error) {
	row := smartHostRow{Node: node, Groups: []smartGroup{}, Disks: len(rows)}
	if n, ok := s.State.Node(node); ok {
		row.Name = n.Name
	}
	ag, hasAgent := s.State.Agent(node)
	row.AgentVersion, row.Feature = ag.Version, hasAgent && ag.HasSmartTests()
	block, cfgPath := s.publishedConfig(node)
	if len(block) == 0 && hasAgent {
		block = ag.SmartTests
	}
	row.Schedule = parseSchedule(block)
	if rv, ok := s.State.SmartRun(node); ok {
		rv := rv
		row.Run, row.NextRun, row.LastError = &rv, rv.NextRun, rv.LastError
	}
	switch {
	case !hasAgent:
		row.Setup = smartSetup{Reason: setupOff}
	case row.Feature:
	case !versionAtLeast(ag.Version, MinSmartAgent):
		row.Setup = smartSetup{Reason: setupUpdate, Version: ag.Version}
	default:
		if cfgPath == "" {
			cfgPath = DefaultAgentConfigPath
		}
		row.Setup = smartSetup{Reason: setupSnippet, Version: ag.Version, Snippet: s.smartSnippet(node), ConfigPath: cfgPath}
	}
	tests, err := s.Smart.SmartTests(store.SmartTestFilter{Node: node, Limit: maxRunScan})
	if err != nil {
		return row, err
	}
	row.LastRun = lastRun(tests)
	if row.Feature {
		row.Groups, err = s.smartGroups(node, rows, chains)
	}
	return row, err
}

// lastRun summarises the run of the newest test: its start, end and the
// count of each result.
func lastRun(tests []store.SmartTest) *smartLastRun {
	if len(tests) == 0 {
		return nil
	}
	if tests[0].RunID == "" {
		// A test outside any run (manual, foreign) stands alone.
		tests = tests[:1]
	}
	id := tests[0].RunID
	out := &smartLastRun{RunID: id, Counts: map[string]int{}}
	for _, t := range tests {
		if t.RunID != id {
			continue
		}
		out.Counts[t.Result]++
		if st := t.StartedAt; !st.IsZero() && (out.StartedAt == nil || st.Before(*out.StartedAt)) {
			out.StartedAt = &st
		}
		if en := t.EndedAt; !en.IsZero() && (out.EndedAt == nil || en.After(*out.EndedAt)) {
			out.EndedAt = &en
		}
	}
	return out
}

// smartGroups lists the redundancy groups of a host (an array or pool, or a
// disk alone) and whether the first full cycle is done: every member has a
// passed or failed long test and a done review.
func (s *Server) smartGroups(node string, rows []disks.Row, chains func(host, comp string) []disks.Chain) ([]smartGroup, error) {
	members := map[string][]string{}
	for _, d := range rows {
		placed := false
		if chains != nil {
			for _, c := range chains(node, d.ID) {
				if c.Array != "" {
					members[c.Array] = append(members[c.Array], d.ID)
					placed = true
				}
			}
		}
		if !placed {
			members[d.ID] = append(members[d.ID], d.ID)
		}
	}
	names := make([]string, 0, len(members))
	for n := range members {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]smartGroup, 0, len(names))
	for _, n := range names {
		done := true
		for _, comp := range members[n] {
			ok, err := s.cycleDone(node, comp)
			if err != nil {
				return nil, err
			}
			if !ok {
				done = false
				break
			}
		}
		out = append(out, smartGroup{Name: n, FirstCycleDone: done})
	}
	return out, nil
}

func (s *Server) cycleDone(node, comp string) (bool, error) {
	tests, err := s.Smart.SmartTests(store.SmartTestFilter{Node: node, Component: comp, Type: "long", Limit: 50})
	if err != nil {
		return false, err
	}
	judged := map[int64]bool{}
	for _, t := range tests {
		if t.Result == "passed" || t.Result == "failed" {
			judged[t.ID] = true
		}
	}
	if len(judged) == 0 {
		return false, nil
	}
	revs, err := s.Smart.SmartReviews(comp, 50)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(revs, func(r store.SmartReview) bool {
		return r.State == "done" && r.TestID != nil && judged[*r.TestID]
	}), nil
}

// smartSnippet is the config to add to a host that does not run tests yet:
// its arrays and pools when the layout has any, else every disk.
func (s *Server) smartSnippet(node string) string {
	var arrays []string
	if s.Storage != nil {
		if h, ok := s.Storage.Host(node); ok {
			for _, st := range h.Stacks {
				if st.Kind == "md" || st.Kind == "zpool" {
					arrays = append(arrays, strings.TrimPrefix(st.ID, "zfs:"))
				}
			}
		}
	}
	sort.Strings(arrays)
	arrays = slices.Compact(arrays)
	var b strings.Builder
	b.WriteString("smart_tests:\n  enabled: true\n  type: long\n  schedule:\n    every: monthly\n    day: 15\n    window: \"01:00-05:00\"\n")
	if len(arrays) > 0 {
		fmt.Fprintf(&b, "  disks: arrays\n  arrays: [%s]\n", strings.Join(arrays, ", "))
	} else {
		b.WriteString("  disks: all\n")
	}
	return b.String()
}

// smartTestView is a test as the API lists it; the payload only on request.
type smartTestView struct {
	ID            int64           `json:"id"`
	Node          string          `json:"node"`
	Component     string          `json:"component"`
	Serial        string          `json:"serial,omitempty"`
	Device        string          `json:"device,omitempty"`
	Groups        []string        `json:"groups,omitempty"`
	Type          string          `json:"type"`
	RunID         string          `json:"runId,omitempty"`
	StartedAt     *time.Time      `json:"startedAt,omitempty"`
	EndedAt       *time.Time      `json:"endedAt,omitempty"`
	Result        string          `json:"result"`
	Detail        string          `json:"detail,omitempty"`
	LBAFirstError *int64          `json:"lbaFirstError,omitempty"`
	PowerOnHours  int64           `json:"powerOnHours"`
	Retries       int             `json:"retries,omitempty"`
	ReportLost    bool            `json:"reportLost,omitempty"`
	Payload       json.RawMessage `json:"payload,omitempty"`
}

func optTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func testView(t store.SmartTest, payload bool) smartTestView {
	v := smartTestView{ID: t.ID, Node: t.Node, Component: t.Component, Serial: t.Serial, Device: t.Device, Groups: t.Groups,
		Type: t.Type, RunID: t.RunID, StartedAt: optTime(t.StartedAt), EndedAt: optTime(t.EndedAt), Result: t.Result,
		Detail: t.Detail, LBAFirstError: t.LBAFirstError, PowerOnHours: t.PowerOnHours, Retries: t.Retries, ReportLost: t.ReportLost}
	if payload && json.Valid(t.Payload) {
		v.Payload = t.Payload
	}
	return v
}

func limitParam(r *http.Request, def, max int) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || n <= 0 {
		return def
	}
	return min(n, max)
}

// GET /api/smart/tests?node=&component=&limit=&payload=1, newest first.
func (s *Server) smartTests(w http.ResponseWriter, r *http.Request) {
	if s.noSmart(w) {
		return
	}
	q := r.URL.Query()
	tests, err := s.Smart.SmartTests(store.SmartTestFilter{Node: q.Get("node"), Component: q.Get("component"), Limit: limitParam(r, defaultTests, maxTests)})
	if err != nil {
		writeJSONCode(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	payload := q.Get("payload") == "1"
	out := make([]smartTestView, 0, len(tests))
	for _, t := range tests {
		out = append(out, testView(t, payload))
	}
	writeJSON(w, out)
}

// smartReviewView is a review as the API lists it; the raw reply text stays
// in the database.
type smartReviewView struct {
	ID        int64  `json:"id"`
	TestID    *int64 `json:"testId,omitempty"`
	Node      string `json:"node"`
	Component string `json:"component"`
	Trigger   string `json:"trigger"`
	Target    string `json:"target,omitempty"`
	State     string `json:"state"`
	Verdict   string `json:"verdict,omitempty"`
	// BaseVerdict is the verdict before any raise for an array partner.
	BaseVerdict string          `json:"baseVerdict,omitempty"`
	Confidence  string          `json:"confidence,omitempty"`
	Summary     string          `json:"summary,omitempty"`
	Reasons     json.RawMessage `json:"reasons,omitempty"`
	ArrayRisk   string          `json:"arrayRisk,omitempty"`
	Actions     json.RawMessage `json:"actions,omitempty"`
	CostUSD     float64         `json:"costUsd,omitempty"`
	Tokens      int64           `json:"tokens,omitempty"`
	Attempts    int             `json:"attempts,omitempty"`
	CreatedAt   *time.Time      `json:"createdAt,omitempty"`
	FinishedAt  *time.Time      `json:"finishedAt,omitempty"`
}

func reviewView(r store.SmartReview) smartReviewView {
	return smartReviewView{ID: r.ID, TestID: r.TestID, Node: r.Node, Component: r.Component, Trigger: r.Trigger, Target: r.Target,
		State: r.State, Verdict: r.Verdict, BaseVerdict: r.BaseVerdict, Confidence: r.Confidence, Summary: r.Summary, Reasons: r.Reasons, ArrayRisk: r.ArrayRisk,
		Actions: r.Actions, CostUSD: r.CostUSD, Tokens: r.Tokens, Attempts: r.Attempts, CreatedAt: optTime(r.CreatedAt), FinishedAt: optTime(r.FinishedAt)}
}

// GET /api/smart/reviews?component=&limit=, newest first.
func (s *Server) smartReviews(w http.ResponseWriter, r *http.Request) {
	if s.noSmart(w) {
		return
	}
	comp := r.URL.Query().Get("component")
	if comp == "" {
		badRequest(w, "component is required")
		return
	}
	revs, err := s.Smart.SmartReviews(comp, limitParam(r, defaultReview, maxReviews))
	if err != nil {
		writeJSONCode(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]smartReviewView, 0, len(revs))
	for _, v := range revs {
		out = append(out, reviewView(v))
	}
	writeJSON(w, out)
}

// StatusError is a refusal with the HTTP status it answers.
type StatusError struct {
	Code int
	Msg  string
}

func (e StatusError) Error() string { return e.Msg }

// writeStatusErr answers a StatusError with its status; any other error is a
// 500.
func writeStatusErr(w http.ResponseWriter, err error) {
	var se StatusError
	if errors.As(err, &se) {
		writeJSONCode(w, se.Code, map[string]string{"error": se.Msg})
		return
	}
	writeJSONCode(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}

// POST /api/smart/reviews {"component"} queues a manual review. The role guard
// lets only an administrator reach it.
func (s *Server) smartReviewPost(w http.ResponseWriter, r *http.Request) {
	if s.SmartReviewer == nil {
		writeJSONCode(w, http.StatusServiceUnavailable, map[string]string{"error": "SMART reviews are off"})
		return
	}
	var in struct {
		Component string `json:"component"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	id, err := s.QueueSmartReview(in.Component, who(r))
	if err != nil {
		writeStatusErr(w, err)
		return
	}
	writeJSONCode(w, http.StatusAccepted, map[string]any{"id": id, "component": in.Component})
}

// QueueSmartReview queues a manual SMART review of a disk component, as
// POST /api/smart/reviews does; the MCP tool queue_smart_review calls it.
// The error is a StatusError.
func (s *Server) QueueSmartReview(component, by string) (int64, error) {
	if s.SmartReviewer == nil {
		return 0, StatusError{http.StatusServiceUnavailable, "SMART reviews are off"}
	}
	if !strings.HasPrefix(component, disks.ComponentPrefix) {
		return 0, StatusError{http.StatusBadRequest, "component must be a disk component such as disk-abc123"}
	}
	known := slices.ContainsFunc(disks.Collect(s.State, ""), func(d disks.Row) bool { return d.ID == component })
	if !known {
		return 0, StatusError{http.StatusNotFound, "no disk " + component}
	}
	return s.SmartReviewer.Manual(component, by)
}

// knownDevices maps the disks of a node, by component and by device name, to
// the device name the agent knows them by ("" when only the component is
// known).
func (s *Server) knownDevices(node string) map[string]string {
	known := map[string]string{}
	for _, d := range disks.Collect(s.State, node) {
		known[d.ID] = ""
	}
	if s.Storage != nil {
		if h, ok := s.Storage.Host(node); ok {
			for _, st := range h.Stacks {
				for _, row := range st.Rows {
					if dev := strings.TrimPrefix(row.Disk, "Disk "); dev != "" && strings.HasPrefix(row.Component, disks.ComponentPrefix) {
						known[row.Component], known[dev] = dev, dev
					}
				}
			}
		}
	}
	if rv, ok := s.State.SmartRun(node); ok {
		for _, d := range rv.Disks {
			if d.Component != "" && d.Device != "" {
				known[d.Component], known[d.Device] = d.Device, d.Device
			}
		}
	}
	return known
}

// POST /api/smart/hosts/{node}/run {"disks","type"} publishes smart-test-run
// to the node's agent; administrators only (role guard). Disks are components or device names of the
// node; the command carries device names.
func (s *Server) smartRun(w http.ResponseWriter, r *http.Request) {
	node := r.PathValue("node")
	if _, ok := s.State.Node(node); !ok {
		writeJSONCode(w, http.StatusNotFound, map[string]string{"error": "no node " + node})
		return
	}
	var in struct {
		Disks []string `json:"disks"`
		Type  string   `json:"type"`
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		badRequest(w, "body: "+err.Error())
		return
	}
	if len(bytes.TrimSpace(body)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			badRequest(w, "body: "+err.Error())
			return
		}
	}
	topic, err := s.RunSmartTest(node, in.Disks, in.Type)
	if err != nil {
		var se StatusError
		if errors.As(err, &se) && se.Code == http.StatusBadRequest {
			badRequest(w, se.Msg)
			return
		}
		writeStatusErr(w, err)
		return
	}
	writeJSONCode(w, http.StatusAccepted, map[string]string{"node": node, "command": "smart-test-run", "topic": topic})
}

// RunSmartTest publishes smart-test-run to a node's agent, as
// POST /api/smart/hosts/{node}/run does; the MCP tool run_smart_test calls
// it. The error is a StatusError. It returns the topic the command went to.
func (s *Server) RunSmartTest(node string, diskArgs []string, typ string) (string, error) {
	if _, ok := s.State.Node(node); !ok {
		return "", StatusError{http.StatusNotFound, "no node " + node}
	}
	if typ != "" && typ != "long" && typ != "short" {
		return "", StatusError{http.StatusBadRequest, `type must be "long" or "short"`}
	}
	known := s.knownDevices(node)
	var devs []string
	for _, d := range diskArgs {
		dev, ok := known[d]
		if !ok {
			return "", StatusError{http.StatusBadRequest, "unknown disk " + strconv.Quote(d) + " on " + node}
		}
		if dev == "" {
			return "", StatusError{http.StatusBadRequest, "the device name of " + strconv.Quote(d) + " is not known yet"}
		}
		devs = append(devs, dev)
	}
	if ag, ok := s.State.Agent(node); !ok || !(ag.HasSmartTests() || slices.Contains(ag.Commands, "smart-test-run")) {
		return "", StatusError{http.StatusConflict, "the agent of " + node + " does not run SMART tests"}
	}
	if s.SmartRun == nil {
		return "", StatusError{http.StatusServiceUnavailable, "mqtt is off"}
	}
	payload, _ := json.Marshal(struct {
		Disks []string `json:"disks,omitempty"`
		Type  string   `json:"type,omitempty"`
	}{devs, typ})
	topic, err := s.SmartRun(node, payload)
	if err != nil {
		return "", StatusError{http.StatusServiceUnavailable, "run not sent: " + err.Error()}
	}
	return topic, nil
}
