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
// minute). A written value carries the time of the disk's newest input, so a
// host that stops reporting leaves the verdict stale like any item.
type Items struct {
	State *state.State
	Store ItemStore
	// Groups gives the redundancy groups of a host, from its storage layout;
	// nil means none.
	Groups func(node string) []RedundancyGroup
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

// inputSeen is, per node and disk component, the time of the newest item
// the agent sent for the disk. Items of this package are left out: they
// carry that same time or the time of a retirement, and must not keep a
// removed disk alive.
func (it *Items) inputSeen() map[string]time.Time {
	out := map[string]time.Time{}
	for _, i := range it.State.Items("") {
		if i.Source == ItemSource || i.Source == disks.Source || i.Seen.IsZero() {
			continue
		}
		comp, _, ok := strings.Cut(i.Key, "/")
		if !ok || !strings.HasPrefix(comp, disks.ComponentPrefix) {
			continue
		}
		if k := nk(i.Node, comp); i.Seen.After(out[k]) {
			out[k] = i.Seen
		}
	}
	return out
}

func key(comp, leaf string) string { return comp + "/" + leaf }

func nk(node, k string) string { return node + "\x00" + k }

// put writes one item when it changed: its value, its meta, its attributes
// or a newer time. It reports nothing when nothing changed, so its own
// writes do not start another round.
func (it *Items) put(node, k, name string, kind state.Kind, raw string, at time.Time, attrs []byte, cur state.Item, have bool) {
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
// false for a review that has no verdict yet (pending, deferred).
func verdictOf(r store.SmartReview) (int, []byte, bool) {
	var v int
	switch r.State {
	case "done":
		var ok bool
		if v, ok = VerdictValue(r.Verdict); !ok {
			return 0, nil, false
		}
	case "failed":
		v = FailedValue
	default:
		return 0, nil, false
	}
	word := r.Verdict
	if r.State == "failed" {
		word = "failed"
	}
	a, _ := json.Marshal(verdictAttrs{Verdict: word, Confidence: r.Confidence, Summary: r.Summary, ReviewID: r.ID, TestID: r.TestID})
	return v, a, true
}

// WriteVerdict writes the verdict item of the disk a review is about, for a
// review that finished: done writes 0 to 3, failed writes -1. A review in
// any other state writes nothing. Call it after the review is stored.
func (it *Items) WriteVerdict(r store.SmartReview) {
	v, attrs, ok := verdictOf(r)
	if !ok {
		return
	}
	it.mu.Lock()
	defer it.mu.Unlock()
	at, name := it.now(), r.Component+" SMART verdict"
	seen := it.inputSeen()
	for _, row := range disks.Collect(it.State, r.Node) {
		if row.ID == r.Component {
			if t := seen[nk(r.Node, row.ID)]; !t.IsZero() {
				at = t
			}
			name = row.Name + " SMART verdict"
		}
	}
	k := key(r.Component, LeafVerdict)
	cur := it.existing()[nk(r.Node, k)]
	delete(it.retired, nk(r.Node, k))
	it.put(r.Node, k, name, state.KindNumber, strconv.Itoa(v), at, attrs, cur, cur.ID != "")
}

// Update recomputes every derived item: the verdict of each disk (held, and
// re-timed to the disk's newest input), overdue tests and the runner state
// for hosts whose manifest has smart-tests, and the redundancy groups. Items
// of a disk or group that is gone from an up host, or of a feature the agent
// dropped, are set to their clear value and removed RetireHold later.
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

	rows := disks.Collect(it.State, "")
	seen := it.inputSeen()
	below := it.failingBelow()
	failing := map[string]bool{} // node + disk component: failing health score
	hosts := map[string]bool{}
	for _, row := range rows {
		hosts[row.Host] = true
		if float64(row.Score) < below {
			failing[nk(row.Host, row.ID)] = true
		}
		rowSeen := seen[nk(row.Host, row.ID)]
		if rowSeen.IsZero() {
			continue
		}
		if up(row.Host) && now.Sub(rowSeen) > GoneAfter {
			continue // removed: not made, so retired below
		}
		agent, hasAgent := it.State.Agent(row.Host)
		// Verdict.
		vk := key(row.ID, LeafVerdict)
		cur, have1 := have[nk(row.Host, vk)]
		rev, found, err := it.Store.LatestReview(row.ID)
		if err != nil {
			it.warn("smart items: latest review", "component", row.ID, "err", err)
			keep(row.Host, vk)
		} else if v, attrs, ok := verdictOf(rev); found && ok {
			it.put(row.Host, vk, row.Name+" SMART verdict", state.KindNumber, strconv.Itoa(v), rowSeen, attrs, cur, have1)
			keep(row.Host, vk)
		} else if have1 {
			it.put(row.Host, vk, cur.Name, state.KindNumber, cur.Value, rowSeen, nil, cur, true)
			keep(row.Host, vk)
		}
		// Overdue.
		if hasAgent && agent.HasSmartTests() {
			ok := key(row.ID, LeafOverdue)
			cur, have2 := have[nk(row.Host, ok)]
			over, known := it.overdue(row.Host, row.ID, agent, now)
			if known {
				it.put(row.Host, ok, row.Name+" SMART test overdue", state.KindBool, strconv.FormatBool(over), rowSeen, nil, cur, have2)
			}
			if known || have2 {
				keep(row.Host, ok)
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
		it.put(a.Node, rk, "SMART test runner failed", state.KindBool, strconv.FormatBool(view.LastError != ""), now, nil, cur, have3)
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
			}
		}
		for node := range nodes {
			groups := it.Groups(node)
			for _, g := range groups {
				need := Redundancy(g.Level, len(g.Members))
				gk := key(g.Component, LeafGroupAtRisk)
				cur, have4 := have[nk(node, gk)]
				if need == 0 {
					continue
				}
				if !up(node) {
					if have4 {
						keep(node, gk)
					}
					continue
				}
				bad := 0
				for _, m := range g.Members {
					if v, ok := verdicts[nk(node, m)]; (ok && v >= 2) || failing[nk(node, m)] {
						bad++
					}
				}
				it.put(node, gk, g.Name+" SMART redundancy at risk", state.KindBool, strconv.FormatBool(bad >= need), now, nil, cur, have4)
				keep(node, gk)
			}
			if !up(node) {
				// Keep what a down host had; nothing is retired while it is silent.
				for k2, i := range have {
					if i.Node == node && strings.HasSuffix(i.Key, "/"+LeafGroupAtRisk) {
						made[k2] = true
					}
				}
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
			it.State.Observe(state.Observation{Node: cur.Node, Key: cur.Key, Source: ItemSource, Raw: raw, Kind: cur.Kind, At: now})
			it.retired[k2] = now
			continue
		}
		if now.Sub(at) >= RetireHold {
			it.State.ForgetItem(cur.Node, cur.Key)
			delete(it.retired, k2)
		}
	}
}

// overdue says whether a disk's newest finished test is older than the
// schedule period plus OverdueGrace. A disk with no test is measured from
// the agent's manifest; known is false when there is nothing to measure
// from yet.
func (it *Items) overdue(node, comp string, a state.Agent, now time.Time) (over, known bool) {
	ref := a.ManifestAt
	tests, err := it.Store.SmartTests(store.SmartTestFilter{Node: node, Component: comp, Limit: 1})
	if err != nil {
		it.warn("smart items: tests", "component", comp, "err", err)
		return false, false
	}
	if len(tests) > 0 && !tests[0].EndedAt.IsZero() {
		ref = tests[0].EndedAt
	}
	if ref.IsZero() {
		return false, false
	}
	return now.Sub(ref) > it.period(node, a)+OverdueGrace, true
}

// period is the schedule period of a host: from the config its agent
// published, else from the manifest's copy; monthly (31 days) when neither
// says. Weekly is 7 days.
func (it *Items) period(node string, a state.Agent) time.Duration {
	if row, ok, err := it.Store.AgentConfig(node); err == nil && ok {
		var c struct {
			Config struct {
				SmartTests json.RawMessage `json:"smart_tests"`
			} `json:"config"`
		}
		if json.Unmarshal(row.Payload, &c) == nil {
			if every := everyOf(c.Config.SmartTests); every != "" {
				return periodOf(every)
			}
		}
	}
	return periodOf(everyOf(a.SmartTests))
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
