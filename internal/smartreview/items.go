package smartreview

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/disklayout"
	"github.com/giovi321/panopticon/internal/disks"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// ItemSource is the source of the derived items.
const ItemSource = "smartreview"

// Leaves and components of the derived items. All sit on the host node:
// <disk>/smart_verdict, <disk>/smart_test_overdue, smart-tests/runner_failed
// and <array>/smart_group_at_risk.
const (
	LeafVerdict      = "smart_verdict"
	LeafOverdue      = "smart_test_overdue"
	LeafGroupAtRisk  = "smart_group_at_risk"
	LeafRunnerFailed = "runner_failed"
	RunnerComponent  = "smart-tests"
)

// Limits of the derived items.
const (
	// OverdueGrace is added to the schedule period before a disk's newest
	// test counts as overdue.
	OverdueGrace = 7 * 24 * time.Hour
	// GoneAfter is how long a disk of an up host must stay silent before it
	// counts as removed: its items are retired, which closes their issues.
	GoneAfter = 48 * time.Hour
	// RetireHold is how long a retired item keeps its clear value before it
	// is removed, so the engine sees the clear.
	RetireHold = 5 * time.Minute

	monthlyPeriod = 31 * 24 * time.Hour
	weeklyPeriod  = 7 * 24 * time.Hour
)

// VerdictValue is the item value of a verdict word: 0 healthy, 1 watch, 2
// replace soon, 3 replace now.
func VerdictValue(word string) (int, bool) {
	switch word {
	case "healthy":
		return 0, true
	case "watch":
		return 1, true
	case "replace_soon":
		return 2, true
	case "replace_now":
		return 3, true
	}
	return 0, false
}

// FailedValue is the item value of a disk whose latest review failed.
const FailedValue = -1

// RedundancyGroup is an md array or the data members of one ZFS top-level
// vdev: the disks (by component) whose loss it survives up to Redundancy.
type RedundancyGroup struct {
	// Component is the item component of the group: raid-md0, pool-tank/mirror-0.
	Component string
	Name      string
	// Level is the md level (raid1, raid5, raid6) or the vdev type (mirror,
	// raidz1, raidz2, raidz3).
	Level string
	// Members are the disk components of the members.
	Members []string
}

// Redundancy is how many bad members a group of this level and size can
// lose before data is at risk: every member of a mirror (2 for a two-way
// mirror or RAID1), 1 for RAID5 and raidz1, 2 for RAID6 and raidz2, 3 for
// raidz3. 0 means the group has no redundancy to lose (RAID0, a stripe) or
// the level is not known, and no item is written.
func Redundancy(level string, members int) int {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "raid1", "mirror":
		if members >= 2 {
			return members
		}
	case "raid5", "raidz", "raidz1":
		return 1
	case "raid6", "raidz2":
		return 2
	case "raidz3":
		return 3
	}
	return 0
}

var vdevSuffix = regexp.MustCompile(`-[0-9]+$`)

// GroupsFromPayload lists the md arrays and ZFS data vdevs of a storage
// payload with the disk components of their members. A member that is not a
// known disk (a file, a partition of an unknown disk) is left out.
func GroupsFromPayload(p disklayout.Payload) []RedundancyGroup {
	byID := make(map[string]disklayout.Device, len(p.Devices))
	for _, d := range p.Devices {
		byID[d.ID] = d
	}
	comp := func(id string) string {
		d, ok := byID[id]
		if !ok {
			return ""
		}
		if d.Type == "part" {
			for _, par := range d.Parents {
				if pd, ok := byID[par]; ok && pd.Type == "disk" {
					return pd.Component
				}
			}
			return ""
		}
		if d.Type == "disk" {
			return d.Component
		}
		return ""
	}
	add := func(g *RedundancyGroup, c string) {
		if c == "" {
			return
		}
		for _, m := range g.Members {
			if m == c {
				return
			}
		}
		g.Members = append(g.Members, c)
	}
	var out []RedundancyGroup
	for _, d := range p.Devices {
		if d.MD == nil {
			continue
		}
		g := RedundancyGroup{Component: "raid-" + d.ID, Name: d.ID, Level: d.MD.Level}
		for _, m := range d.MD.Members {
			add(&g, comp(m.ID))
		}
		out = append(out, g)
	}
	pools := map[string]bool{}
	for _, d := range p.Devices {
		if d.Type == "zpool" {
			pools[strings.TrimPrefix(d.ID, "zfs:")] = true
		}
	}
	idx := map[string]int{}
	for _, z := range p.ZFSDevices {
		rest := strings.TrimPrefix(z.Vdev, "zfs:")
		pool, rest, _ := strings.Cut(rest, "/")
		top, _, _ := strings.Cut(rest, "/")
		if !pools[pool] || top == "" || z.ID == "" {
			continue
		}
		switch z.Role {
		case "cache", "log", "special", "dedup", "spare":
			continue
		}
		if strings.HasPrefix(top, "spares") || strings.HasPrefix(top, "cache") || strings.HasPrefix(top, "logs") ||
			strings.HasPrefix(top, "special") || strings.HasPrefix(top, "dedup") {
			continue
		}
		key := "pool-" + pool + "/" + top
		i, ok := idx[key]
		if !ok {
			out = append(out, RedundancyGroup{Component: key, Name: pool + " " + top, Level: vdevSuffix.ReplaceAllString(top, "")})
			i = len(out) - 1
			idx[key] = i
		}
		add(&out[i], comp(z.ID))
	}
	return out
}

// ItemStore is the part of the store Items reads.
type ItemStore interface {
	LatestReview(component string) (store.SmartReview, bool, error)
	SmartTests(f store.SmartTestFilter) ([]store.SmartTest, error)
	AgentConfig(node string) (store.AgentConfigRow, bool, error)
}

// Items keeps the derived SMART items on the host nodes current, as
// internal/disks does for the health score. The service calls WriteVerdict
// when a review finishes and Update when the state, a manifest, a test result
// or a review changes (Run does it, at most once in two seconds, and every
// minute). Every written value carries the time of the host's own newest
// input, never the clock: derived items must not move a host's last-seen
// time, or a silent host would read up for ever.
type Items struct {
	State *state.State
	Store ItemStore
	// Groups gives the redundancy groups of a host from its storage layout.
	// known is true only for a layout whose latest payload is complete; while
	// it is false the group items of the host are left as they are.
	Groups func(node string) (groups []RedundancyGroup, known bool)
	// Rules gives the current rules, for the failing health score (the raise
	// limit of "Disk health low"); nil or no such rule means 60.
	Rules func() []engine.Rule
	Now   func() time.Time
	Log   *slog.Logger

	mu sync.Mutex
	// retired holds the items already set to their clear value, with when.
	retired map[string]time.Time
}

type verdictAttrs struct {
	Verdict    string `json:"verdict"`
	Confidence string `json:"confidence,omitempty"`
	Summary    string `json:"summary,omitempty"`
	ReviewID   int64  `json:"reviewId"`
	TestID     *int64 `json:"testId,omitempty"`
	// ReviewFailed is set when the latest review failed but the item keeps
	// the earlier verdict of replace soon or worse, so its issue stays open.
	ReviewFailed bool `json:"reviewFailed,omitempty"`
}

func (it *Items) now() time.Time {
	if it.Now != nil {
		return it.Now()
	}
	return time.Now()
}

func (it *Items) warn(msg string, args ...any) {
	if it.Log != nil {
		it.Log.Warn(msg, args...)
	}
}

func (it *Items) failingBelow() float64 {
	if it.Rules != nil {
		if v, ok := FailingBelow(it.Rules()); ok {
			return v
		}
	}
	return DefaultFailingBelow
}

// hostTimes is, per node and per disk component, the time of the newest item
// the agent sent. Items of this package, of the score and of the layout are
// left out: they carry these same times, and must not keep a removed disk or
// a silent host alive.
type hostTimes struct {
	node map[string]time.Time
	disk map[string]time.Time // node + "\x00" + component
}

func (it *Items) inputTimes() hostTimes {
	out := hostTimes{node: map[string]time.Time{}, disk: map[string]time.Time{}}
	for _, i := range it.State.Items("") {
		if i.Source == ItemSource || i.Source == disks.Source || i.Source == disklayout.Source || i.Seen.IsZero() {
			continue
		}
		if i.Seen.After(out.node[i.Node]) {
			out.node[i.Node] = i.Seen
		}
		comp, _, ok := strings.Cut(i.Key, "/")
		if !ok || !strings.HasPrefix(comp, disks.ComponentPrefix) {
			continue
		}
		if k := nk(i.Node, comp); i.Seen.After(out.disk[k]) {
			out.disk[k] = i.Seen
		}
	}
	return out
}

func key(comp, leaf string) string { return comp + "/" + leaf }

func nk(node, k string) string { return node + "\x00" + k }

// put writes one item when it changed: its value, its meta, its attributes
// or a newer time. It writes nothing when nothing changed, so its own
// writes do not start another round.
func (it *Items) put(node, k, name string, kind state.Kind, raw string, at time.Time, attrs []byte, cur state.Item, have bool) {
	if at.IsZero() {
		return
	}
	if !have || cur.Name != name || cur.Kind != kind {
		it.State.SetItemMeta(node, k, ItemSource, state.Meta{Name: name, Kind: kind})
	}
	if !have || cur.Value != raw || at.After(cur.Seen) {
		it.State.Observe(state.Observation{Node: node, Key: k, Source: ItemSource, Raw: raw, Kind: kind, At: at})
	}
	if attrs != nil && (!have || !bytes.Equal(cur.Attributes, attrs)) {
		it.State.SetItemAttributes(node, k, ItemSource, attrs)
	}
}

func (it *Items) existing() map[string]state.Item {
	out := map[string]state.Item{}
	for _, i := range it.State.Items("") {
		if i.Source == ItemSource {
			out[nk(i.Node, i.Key)] = i
		}
	}
	return out
}

// verdictOf maps a finished review to its item value and attributes. ok is
// false for a review that has no verdict yet (pending, deferred). A failed
// review writes -1, except over an earlier verdict of replace soon or worse
// (cur): that keeps its value, so the open replace issue keeps paging, and
// the attributes say the review failed.
func verdictOf(r store.SmartReview, cur state.Item, have bool) (int, []byte, bool) {
	var v int
	switch r.State {
	case "done":
		var ok bool
		if v, ok = VerdictValue(r.Verdict); !ok {
			return 0, nil, false
		}
		a, _ := json.Marshal(verdictAttrs{Verdict: r.Verdict, Confidence: r.Confidence, Summary: r.Summary, ReviewID: r.ID, TestID: r.TestID})
		return v, a, true
	case "failed":
		if have && cur.Num != nil && *cur.Num >= 2 {
			var a verdictAttrs
			if json.Unmarshal(cur.Attributes, &a) != nil || a.Verdict == "" {
				a = verdictAttrs{Verdict: wordOf(int(*cur.Num))}
			}
			a.ReviewFailed = true
			b, _ := json.Marshal(a)
			return int(*cur.Num), b, true
		}
		a, _ := json.Marshal(verdictAttrs{Verdict: "failed", Summary: r.Summary, ReviewID: r.ID, TestID: r.TestID})
		return FailedValue, a, true
	}
	return 0, nil, false
}

func wordOf(v int) string {
	return [...]string{"healthy", "watch", "replace_soon", "replace_now"}[max(0, min(v, 3))]
}

// WriteVerdict writes the verdict item of the disk a review is about, for a
// review that finished: done writes 0 to 3, failed writes -1 (or keeps an
// earlier 2 or 3, see verdictOf). A review in any other state writes
// nothing. Call it after the review is stored.
func (it *Items) WriteVerdict(r store.SmartReview) {
	it.mu.Lock()
	defer it.mu.Unlock()
	k := key(r.Component, LeafVerdict)
	cur, have := it.existing()[nk(r.Node, k)]
	v, attrs, ok := verdictOf(r, cur, have)
	if !ok {
		return
	}
	times := it.inputTimes()
	at, name := times.disk[nk(r.Node, r.Component)], r.Component+" SMART verdict"
	if at.IsZero() {
		at = times.node[r.Node]
	}
	for _, row := range disks.Collect(it.State, r.Node) {
		if row.ID == r.Component {
			name = disks.RowLabel(row) + " SMART verdict"
		}
	}
	delete(it.retired, nk(r.Node, k))
	it.put(r.Node, k, name, state.KindNumber, strconv.Itoa(v), at, attrs, cur, have)
}

// scope is the part of the schedule that decides which disks are tested.
type scope struct {
	typ      string
	arrays   bool // disks: arrays
	names    []string
	excluded []string
	every    string
}

// Update recomputes every derived item: the verdict of each disk (held, and
// re-timed to the disk's newest input), overdue tests and the runner state
// for hosts whose manifest has smart-tests, and the redundancy groups. An
// item whose disk, group, test scope or feature is gone is set to its clear
// value and removed RetireHold later, but only on evidence: the host is up,
// and for a disk the host still reports other disks while this one has been
// silent for GoneAfter; for a group the layout is complete and omits it.
func (it *Items) Update() {
	it.mu.Lock()
	defer it.mu.Unlock()
	now := it.now()
	have := it.existing()
	made := map[string]bool{}
	if it.retired == nil {
		it.retired = map[string]time.Time{}
	}
	upNode := map[string]bool{}
	up := func(node string) bool {
		v, ok := upNode[node]
		if !ok {
			n, found := it.State.Node(node)
			v = found && it.State.NodeState(n) == "up"
			upNode[node] = v
		}
		return v
	}
	keep := func(node, k string) { made[nk(node, k)] = true }

	times := it.inputTimes()
	rows := disks.Collect(it.State, "")
	below := it.failingBelow()
	failing := map[string]bool{} // node + disk component: failing health score
	hosts := map[string]bool{}
	// A disk whose host still reports other disks within its stale time while
	// this one is silent has been removed, not just quiet.
	freshDisks := map[string]int{}
	for _, row := range rows {
		hosts[row.Host] = true
		if t := times.disk[nk(row.Host, row.ID)]; !t.IsZero() && now.Sub(t) <= it.State.StaleAfterFor(row.Host) {
			freshDisks[row.Host]++
		}
	}
	scopes := map[string]*scope{}
	groupsOf := map[string][]RedundancyGroup{}
	known := map[string]bool{}
	nodeScope := func(node string, a state.Agent) *scope {
		sc, ok := scopes[node]
		if !ok {
			sc = it.scopeOf(node, a)
			scopes[node] = sc
		}
		return sc
	}
	if it.Groups != nil {
		for h := range hosts {
			groupsOf[h], known[h] = it.Groups(h)
		}
	}
	inScope := func(node string, row disks.Row, sc *scope) (in, decided bool) {
		for _, x := range sc.excluded {
			if sameDisk(x, row) {
				return false, true
			}
		}
		if !sc.arrays {
			return true, true
		}
		if !known[node] {
			return false, false
		}
		for _, g := range groupsOf[node] {
			if !groupNamed(g, sc.names) {
				continue
			}
			for _, m := range g.Members {
				if m == row.ID {
					return true, true
				}
			}
		}
		return false, true
	}

	for _, row := range rows {
		if float64(row.Score) < below {
			failing[nk(row.Host, row.ID)] = true
		}
		rowSeen := times.disk[nk(row.Host, row.ID)]
		if rowSeen.IsZero() {
			continue
		}
		if up(row.Host) && now.Sub(rowSeen) > GoneAfter && freshDisks[row.Host] > 0 {
			continue // removed: not made, so retired below
		}
		agent, hasAgent := it.State.Agent(row.Host)
		// Verdict.
		vk := key(row.ID, LeafVerdict)
		cur, have1 := have[nk(row.Host, vk)]
		rev, found, err := it.Store.LatestReview(row.ID) // by component: the serial is the identity, so a moved drive keeps its verdict
		if err != nil {
			it.warn("smart items: latest review", "component", row.ID, "err", err)
			keep(row.Host, vk)
		} else if v, attrs, ok := verdictOf(rev, cur, have1); found && ok {
			it.put(row.Host, vk, disks.RowLabel(row)+" SMART verdict", state.KindNumber, strconv.Itoa(v), rowSeen, attrs, cur, have1)
			keep(row.Host, vk)
		} else if have1 {
			it.put(row.Host, vk, cur.Name, state.KindNumber, cur.Value, rowSeen, nil, cur, true)
			keep(row.Host, vk)
		}
		// Overdue.
		if hasAgent && agent.HasSmartTests() {
			ok := key(row.ID, LeafOverdue)
			cur, have2 := have[nk(row.Host, ok)]
			sc := nodeScope(row.Host, agent)
			in, decided := inScope(row.Host, row, sc)
			if !decided {
				if have2 {
					keep(row.Host, ok)
				}
			} else if in {
				if over, known := it.overdue(row.Host, row.ID, agent, sc, now); known {
					it.put(row.Host, ok, disks.RowLabel(row)+" SMART test overdue", state.KindBool, strconv.FormatBool(over), rowSeen, nil, cur, have2)
					keep(row.Host, ok)
				} else if have2 {
					keep(row.Host, ok)
				}
			}
		}
	}
	// Runner state.
	for _, a := range it.State.Agents() {
		rk := key(RunnerComponent, LeafRunnerFailed)
		if !a.HasSmartTests() {
			continue
		}
		cur, have3 := have[nk(a.Node, rk)]
		if !up(a.Node) {
			if have3 {
				keep(a.Node, rk)
			}
			continue
		}
		view, _ := it.State.SmartRun(a.Node)
		it.put(a.Node, rk, "SMART test runner failed", state.KindBool, strconv.FormatBool(view.LastError != ""), times.node[a.Node], nil, cur, have3)
		keep(a.Node, rk)
	}
	// Groups.
	if it.Groups != nil {
		verdicts := map[string]float64{}
		for _, i := range it.State.Items("") {
			if i.Source == ItemSource && strings.HasSuffix(i.Key, "/"+LeafVerdict) && i.Num != nil {
				verdicts[nk(i.Node, strings.TrimSuffix(i.Key, "/"+LeafVerdict))] = *i.Num
			}
		}
		nodes := map[string]bool{}
		for h := range hosts {
			nodes[h] = true
		}
		for _, i := range have {
			if strings.HasSuffix(i.Key, "/"+LeafGroupAtRisk) {
				nodes[i.Node] = true
				if _, ok := known[i.Node]; !ok {
					groupsOf[i.Node], known[i.Node] = it.Groups(i.Node)
				}
			}
		}
		for node := range nodes {
			if !known[node] || !up(node) {
				// No complete layout, or a silent host: keep what is there.
				for k2, i := range have {
					if i.Node == node && strings.HasSuffix(i.Key, "/"+LeafGroupAtRisk) {
						made[k2] = true
					}
				}
				if !known[node] || !up(node) {
					continue
				}
			}
			for _, g := range groupsOf[node] {
				need := Redundancy(g.Level, len(g.Members))
				if need == 0 {
					continue
				}
				gk := key(g.Component, LeafGroupAtRisk)
				cur, have4 := have[nk(node, gk)]
				bad := 0
				for _, m := range g.Members {
					if v, ok := verdicts[nk(node, m)]; (ok && v >= 2) || failing[nk(node, m)] {
						bad++
					}
				}
				it.put(node, gk, g.Name+" SMART redundancy at risk", state.KindBool, strconv.FormatBool(bad >= need), times.node[node], nil, cur, have4)
				keep(node, gk)
			}
		}
	}
	// Retire.
	for k2, cur := range have {
		if made[k2] {
			delete(it.retired, k2)
			continue
		}
		if !up(cur.Node) {
			continue
		}
		at, done := it.retired[k2]
		if !done {
			raw := "false"
			if cur.Kind == state.KindNumber {
				raw = "0"
			}
			// Stamped with the host's own time, so the clear does not move its last-seen.
			it.State.Observe(state.Observation{Node: cur.Node, Key: cur.Key, Source: ItemSource, Raw: raw, Kind: cur.Kind, At: maxTime(times.node[cur.Node], cur.Seen)})
			it.retired[k2] = now
			continue
		}
		if now.Sub(at) >= RetireHold {
			it.State.ForgetItem(cur.Node, cur.Key)
			delete(it.retired, k2)
		}
	}
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// sameDisk reports whether an exclude entry of the schedule names the disk:
// by component, serial or the part after "disk-".
func sameDisk(entry string, row disks.Row) bool {
	e := strings.ToLower(strings.TrimSpace(entry))
	if e == "" {
		return false
	}
	return e == strings.ToLower(row.ID) || e == strings.TrimPrefix(strings.ToLower(row.ID), disks.ComponentPrefix) ||
		(row.Serial != "" && e == strings.ToLower(row.Serial)) || e == strings.ToLower(row.Name)
}

// groupNamed reports whether a group is one of the named arrays or pools.
func groupNamed(g RedundancyGroup, names []string) bool {
	for _, n := range names {
		if n == g.Name || g.Component == "raid-"+n || g.Component == "pool-"+n || strings.HasPrefix(g.Component, "pool-"+n+"/") {
			return true
		}
	}
	return false
}

// overdue says whether a disk's newest finished long (or configured type)
// test that passed or failed is older than the schedule period plus
// OverdueGrace. Skipped, aborted, timed out and errored results do not count.
// A disk with no such test is measured from the host's manifest time; known is
// false when there is nothing to measure from yet.
func (it *Items) overdue(node, comp string, a state.Agent, sc *scope, now time.Time) (over, known bool) {
	var ref time.Time
	typ := sc.typ
	if typ == "" {
		typ = "long"
	}
	for _, res := range []string{"passed", "failed"} {
		tests, err := it.Store.SmartTests(store.SmartTestFilter{Node: node, Component: comp, Type: typ, Result: res, Limit: 1})
		if err != nil {
			it.warn("smart items: tests", "component", comp, "err", err)
			return false, false
		}
		if len(tests) > 0 && tests[0].EndedAt.After(ref) {
			ref = tests[0].EndedAt
		}
	}
	if ref.IsZero() {
		ref = a.ManifestAt
	}
	if ref.IsZero() {
		return false, false
	}
	return now.Sub(ref) > periodOf(sc.every)+OverdueGrace, true
}

// scopeOf reads the test scope and period of a host: from the config its
// agent published, else from the manifest's copy of smart_tests.
func (it *Items) scopeOf(node string, a state.Agent) *scope {
	sc := &scope{}
	apply := func(raw json.RawMessage) bool {
		if len(raw) == 0 {
			return false
		}
		var b struct {
			Type     string          `json:"type"`
			Schedule json.RawMessage `json:"schedule"`
			Disks    string          `json:"disks"`
			Arrays   []string        `json:"arrays"`
			Exclude  []string        `json:"exclude"`
		}
		if json.Unmarshal(raw, &b) != nil {
			return false
		}
		sc.typ = strings.ToLower(b.Type)
		sc.arrays = strings.ToLower(b.Disks) == "arrays"
		sc.names, sc.excluded = b.Arrays, b.Exclude
		sc.every = everyOf(raw)
		return true
	}
	if row, ok, err := it.Store.AgentConfig(node); err == nil && ok {
		var c struct {
			Config struct {
				SmartTests json.RawMessage `json:"smart_tests"`
			} `json:"config"`
		}
		if json.Unmarshal(row.Payload, &c) == nil && apply(c.Config.SmartTests) {
			return sc
		}
	}
	apply(a.SmartTests)
	return sc
}

// everyOf reads "every" out of a smart_tests block: schedule.every, or a
// schedule given as the word itself.
func everyOf(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var b struct {
		Schedule json.RawMessage `json:"schedule"`
	}
	if json.Unmarshal(raw, &b) != nil || len(b.Schedule) == 0 {
		return ""
	}
	var word string
	if json.Unmarshal(b.Schedule, &word) == nil {
		return strings.ToLower(word)
	}
	var s struct {
		Every string `json:"every"`
	}
	if json.Unmarshal(b.Schedule, &s) == nil {
		return strings.ToLower(s.Every)
	}
	return ""
}

func periodOf(every string) time.Duration {
	if every == "weekly" {
		return weeklyPeriod
	}
	return monthlyPeriod
}

// Run updates after the state changes (at most once in two seconds) and
// every minute until ctx ends.
func (it *Items) Run(ctx context.Context) {
	ch, cancel := it.State.Subscribe()
	defer cancel()
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	it.Update()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-ch:
			select {
			case <-time.After(2 * time.Second):
			case <-ctx.Done():
				return
			}
		}
		it.Update()
	}
}
