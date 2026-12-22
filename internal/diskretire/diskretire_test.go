package diskretire_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/diskretire"
	"github.com/giovi321/panopticon/internal/disks"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

type rig struct {
	t   *testing.T
	now time.Time
	st  *state.State
	db  *store.Store
	eng *engine.Engine
	svc *diskretire.Service
}

func (r *rig) clock() time.Time { return r.now }

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, now: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)}
	r.st = state.New(r.clock, 5*time.Minute)
	db, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r.db = db
	r.eng = engine.New(db, r.st, r.clock, 5*time.Minute, nil)
	if err := r.eng.Load(); err != nil {
		t.Fatal(err)
	}
	rs, _ := r.eng.Rules()
	for _, x := range rs {
		r.eng.DeleteRule(x.ID)
	}
	if _, err := r.eng.CreateRule(engine.Rule{Name: "temp", Enabled: true, Selector: engine.Selector{Key: "disk-*/disk_temperature"},
		Raise: "[VALUE] > 50", RaiseFor: "0s", Clear: "[VALUE] < 45", ClearFor: "0s", Severity: engine.SevWarning}); err != nil {
		t.Fatal(err)
	}
	r.st.SetNodeInfo("host1", "host1", "", "server-status")
	r.st.EnsureNode("host1", "host", "server-status")
	r.svc = &diskretire.Service{State: r.st, Store: db, Issues: r.eng, Now: r.clock}
	if err := r.svc.Load(); err != nil {
		t.Fatal(err)
	}
	return r
}

// disk publishes one disk's items as the agent does, at the rig's time, or
// as a retained replay (no time) with retained.
func (r *rig) disk(serial, dev, temp string, retained bool) {
	comp := "disk-" + strings.ToLower(serial)
	at := r.now
	if retained {
		at = time.Time{}
	}
	r.st.SetItemMeta("host1", comp+"/disk_temperature", "server-status", state.Meta{Name: "host1 Disk " + dev + " Temperature", Kind: state.KindNumber})
	r.st.Observe(state.Observation{Node: "host1", Key: comp + "/disk_temperature", Source: "server-status", Raw: temp, At: at})
	r.st.Observe(state.Observation{Node: "host1", Key: comp + "/disk_serial", Source: "server-status", Raw: serial, At: at})
	r.st.Observe(state.Observation{Node: "host1", Key: comp + "/disk_model", Source: "server-status", Raw: "Model " + serial, At: at})
}

func (r *rig) items(comp string) int {
	n := 0
	for _, it := range r.st.Items("host1") {
		if strings.HasPrefix(it.Key, comp+"/") {
			n++
		}
	}
	return n
}

func TestRetireWithReplacement(t *testing.T) {
	r := newRig(t)
	r.disk("SER0001", "sda", "60", false)
	r.disk("SER0002", "sdb", "30", false)
	r.st.Observe(state.Observation{Node: "host1", Key: "disk-ser0001/smart_verdict", Source: "smartreview", Raw: "3", At: r.now})
	r.eng.Evaluate()
	open, _ := r.eng.Issues(false)
	if len(open) != 1 {
		t.Fatalf("open %d", len(open))
	}
	r.now = r.now.Add(time.Hour)
	res, err := r.svc.Retire(diskretire.Request{Component: "disk-ser0001", ReplacedBy: "disk-ser0002", Note: "swapped in the bay", By: "alex"})
	if err != nil {
		t.Fatal(err)
	}
	if r.items("disk-ser0001") != 0 || r.items("disk-ser0002") != 3 {
		t.Fatalf("items left %d / %d", r.items("disk-ser0001"), r.items("disk-ser0002"))
	}
	rec := res.Retirement
	if rec.ID == 0 || rec.Node != "host1" || rec.Serial != "SER0001" || rec.Device != "sda" || rec.Model != "Model SER0001" ||
		rec.ReplacedBy != "disk-ser0002" || rec.ReplacedBySerial != "SER0002" || rec.ReplacedByDevice != "sdb" ||
		rec.RetiredBy != "alex" || rec.Note != "swapped in the bay" || !rec.RetiredAt.Equal(r.now) {
		t.Fatalf("record %+v", rec)
	}
	if len(res.ResolvedIssues) != 1 || res.ResolvedIssues[0] != open[0].ID {
		t.Fatalf("resolved %v", res.ResolvedIssues)
	}
	p, _ := r.eng.Issue(open[0].ID)
	if p.State != engine.StateResolved {
		t.Fatalf("state %s", p.State)
	}
	var note string
	for _, ev := range p.Events {
		if ev.Kind == engine.EvComment {
			note = ev.Text
		}
	}
	if note != "Disk removed by alex; replaced by SER0002. swapped in the bay" {
		t.Fatalf("note %q", note)
	}
	stored, _ := r.db.DiskRetirements("host1")
	if len(stored) != 1 || stored[0].ID != rec.ID {
		t.Fatalf("stored %+v", stored)
	}
	if rows := disks.Collect(r.st, "host1"); len(rows) != 1 || rows[0].ID != "disk-ser0002" {
		t.Fatalf("rows %+v", rows)
	}
	// Nothing opens again on the next pass.
	r.eng.Evaluate()
	if open, _ := r.eng.Issues(false); len(open) != 0 {
		t.Fatalf("open after retire %d", len(open))
	}
}

func TestRetireWithoutReplacement(t *testing.T) {
	r := newRig(t)
	r.disk("SER0001", "sda", "60", false)
	r.eng.Evaluate()
	res, err := r.svc.Retire(diskretire.Request{Component: "disk-ser0001", By: "alex"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Retirement.ReplacedBy != "" || len(res.ResolvedIssues) != 1 {
		t.Fatalf("%+v", res)
	}
	p, _ := r.eng.Issue(res.ResolvedIssues[0])
	if p.Events[1].Text != "Disk removed by alex" {
		t.Fatalf("note %q", p.Events[1].Text)
	}
}

func TestRetireRefusals(t *testing.T) {
	r := newRig(t)
	r.disk("SER0001", "sda", "30", false)
	if _, err := r.svc.Retire(diskretire.Request{Component: "disk-nosuch", By: "alex"}); !errors.Is(err, engine.ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if _, err := r.svc.Retire(diskretire.Request{Component: "disk-ser0001", ReplacedBy: "disk-ser0001", By: "alex"}); !errors.Is(err, engine.ErrInvalid) {
		t.Fatalf("replaced by itself: %v", err)
	}
	if _, err := r.svc.Retire(diskretire.Request{Component: "disk-ser0001", ReplacedBy: "disk-nosuch", By: "alex"}); !errors.Is(err, engine.ErrInvalid) {
		t.Fatalf("unknown replacement: %v", err)
	}
	if _, err := r.svc.Retire(diskretire.Request{Component: "disk-ser0001", Note: strings.Repeat("x", 501), By: "alex"}); !errors.Is(err, engine.ErrInvalid) {
		t.Fatalf("long note: %v", err)
	}
	if _, err := r.svc.Retire(diskretire.Request{Component: "disk-ser0001", Host: "other", By: "alex"}); !errors.Is(err, engine.ErrNotFound) {
		t.Fatalf("wrong host: %v", err)
	}
	if r.items("disk-ser0001") != 3 {
		t.Fatal("a refused retire removed items")
	}
}

func TestRetainedReplayDoesNotBringTheDiskBack(t *testing.T) {
	r := newRig(t)
	r.disk("SER0001", "sda", "30", false)
	r.now = r.now.Add(time.Hour)
	if _, err := r.svc.Retire(diskretire.Request{Component: "disk-ser0001", By: "alex"}); err != nil {
		t.Fatal(err)
	}
	// The broker replays the retained values after a reconnect.
	r.now = r.now.Add(time.Hour)
	r.disk("SER0001", "sda", "30", true)
	r.svc.Sweep()
	if r.items("disk-ser0001") != 0 {
		t.Fatalf("retained replay kept %d items", r.items("disk-ser0001"))
	}
	// After a restart the retirement still holds.
	svc2 := &diskretire.Service{State: r.st, Store: r.db, Issues: r.eng, Now: r.clock}
	if err := svc2.Load(); err != nil {
		t.Fatal(err)
	}
	r.disk("SER0001", "sda", "30", true)
	svc2.Sweep()
	if r.items("disk-ser0001") != 0 {
		t.Fatal("retained replay after a restart kept items")
	}
	if act, _ := r.db.ActiveDiskRetirements(); len(act) != 1 {
		t.Fatalf("active %d", len(act))
	}
}

func TestRetiredDiskThatReportsAgainComesBack(t *testing.T) {
	r := newRig(t)
	r.disk("SER0001", "sda", "30", false)
	r.now = r.now.Add(time.Hour)
	if _, err := r.svc.Retire(diskretire.Request{Component: "disk-ser0001", By: "alex"}); err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(time.Hour)
	r.disk("SER0001", "sdc", "31", false)
	r.svc.Sweep()
	if r.items("disk-ser0001") != 3 {
		t.Fatalf("items %d", r.items("disk-ser0001"))
	}
	rows := disks.Collect(r.st, "host1")
	if len(rows) != 1 || rows[0].Name != "Disk sdc" {
		t.Fatalf("rows %+v", rows)
	}
	all, _ := r.db.DiskRetirements("host1")
	if len(all) != 1 || !all[0].ReturnedAt.Equal(r.now) {
		t.Fatalf("record %+v", all)
	}
	// Its retained values after that are its own again.
	r.disk("SER0001", "sdc", "31", true)
	r.svc.Sweep()
	if r.items("disk-ser0001") != 3 {
		t.Fatal("items removed after the disk came back")
	}
}

func TestLinks(t *testing.T) {
	r := newRig(t)
	r.disk("SER0001", "sda", "30", false)
	r.disk("SER0002", "sdb", "30", false)
	if _, err := r.svc.Retire(diskretire.Request{Component: "disk-ser0001", ReplacedBy: "disk-ser0002", By: "alex"}); err != nil {
		t.Fatal(err)
	}
	reps, err := r.svc.Replaces("host1")
	if err != nil {
		t.Fatal(err)
	}
	got := reps[diskretire.NodeDisk{Node: "host1", Component: "disk-ser0002"}]
	if len(got) != 1 || got[0].Serial != "SER0001" || got[0].Device != "sda" {
		t.Fatalf("replaces %+v", reps)
	}
}

func TestSweepResolvesAnIssueRaisedOnAReturningDerivedItem(t *testing.T) {
	r := newRig(t)
	if _, err := r.eng.CreateRule(engine.Rule{Name: "faulty", Enabled: true, Selector: engine.Selector{Key: "disk-*/md_member_faulty"},
		Raise: "[VALUE] == 1", RaiseFor: "0s", Clear: "[VALUE] == 0", ClearFor: "0s", Severity: engine.SevWarning}); err != nil {
		t.Fatal(err)
	}
	r.disk("SER0001", "sda", "30", false)
	r.now = r.now.Add(time.Hour)
	rec, err := r.svc.Retire(diskretire.Request{Component: "disk-ser0001", By: "alex"})
	if err != nil {
		t.Fatal(err)
	}
	// The layout tracker writes a derived item of the disk again, with a fresh time.
	r.now = r.now.Add(time.Minute)
	r.st.Observe(state.Observation{Node: "host1", Key: "disk-ser0001/md_member_faulty", Source: "disklayout", Raw: "1", At: r.now})
	r.eng.Evaluate()
	open, _ := r.eng.Issues(false)
	if len(open) != 1 {
		t.Fatalf("open %d", len(open))
	}
	r.svc.Sweep()
	if r.items("disk-ser0001") != 0 {
		t.Fatalf("items %d", r.items("disk-ser0001"))
	}
	p, _ := r.eng.Issue(open[0].ID)
	if p.State != engine.StateResolved {
		t.Fatalf("issue %s", p.State)
	}
	var note string
	for _, ev := range p.Events {
		if ev.Kind == engine.EvComment {
			note = ev.Text
		}
	}
	if note != diskretire.IssueNote(rec.Retirement) {
		t.Fatalf("note %q", note)
	}
	if act, _ := r.db.ActiveDiskRetirements(); len(act) != 1 {
		t.Fatal("a derived item ended the retirement")
	}
}

func TestRetireTwiceIsAConflict(t *testing.T) {
	r := newRig(t)
	r.disk("SER0001", "sda", "30", false)
	if _, err := r.svc.Retire(diskretire.Request{Component: "disk-ser0001", By: "alex"}); err != nil {
		t.Fatal(err)
	}
	// A retained replay brings the row back before the sweep.
	r.disk("SER0001", "sda", "30", true)
	if _, err := r.svc.Retire(diskretire.Request{Component: "disk-ser0001", By: "alex"}); !errors.Is(err, engine.ErrConflict) {
		t.Fatalf("%v", err)
	}
}

func TestReturnCountsFromTheDisksLastReport(t *testing.T) {
	r := newRig(t)
	r.disk("SER0001", "sda", "30", false)
	last := r.now
	r.now = r.now.Add(time.Hour)
	res, err := r.svc.Retire(diskretire.Request{Component: "disk-ser0001", By: "alex"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Retirement.LastSeen.Equal(last) {
		t.Fatalf("last seen %v", res.Retirement.LastSeen)
	}
	// A report stamped before the retirement but after the disk's last one
	// (another clock) is a return.
	r.st.Observe(state.Observation{Node: "host1", Key: "disk-ser0001/disk_temperature", Source: "server-status", Raw: "31", At: last.Add(time.Minute)})
	r.svc.Sweep()
	if act, _ := r.db.ActiveDiskRetirements(); len(act) != 0 {
		t.Fatal("not counted as a return")
	}
}

func TestReturnedRetirementLeavesReplaces(t *testing.T) {
	r := newRig(t)
	r.disk("SER0001", "sda", "30", false)
	r.disk("SER0002", "sdb", "30", false)
	r.now = r.now.Add(time.Hour)
	if _, err := r.svc.Retire(diskretire.Request{Component: "disk-ser0001", ReplacedBy: "disk-ser0002", By: "alex"}); err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(time.Hour)
	r.disk("SER0001", "sda", "30", false)
	r.svc.Sweep()
	reps, _ := r.svc.Replaces("host1")
	if len(reps) != 0 {
		t.Fatalf("replaces %+v", reps)
	}
}

func TestDeviceIsEmptyForAConfigName(t *testing.T) {
	r := newRig(t)
	r.st.SetItemMeta("host1", "disk-ser0003/disk_temperature", "server-status", state.Meta{Name: "host1 Backup Temperature", Kind: state.KindNumber})
	r.st.Observe(state.Observation{Node: "host1", Key: "disk-ser0003/disk_temperature", Source: "server-status", Raw: "30", At: r.now})
	r.st.Observe(state.Observation{Node: "host1", Key: "disk-ser0003/disk_serial", Source: "server-status", Raw: "SER0003", At: r.now})
	res, err := r.svc.Retire(diskretire.Request{Component: "disk-ser0003", By: "alex"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Retirement.Device != "" {
		t.Fatalf("device %q", res.Retirement.Device)
	}
}
