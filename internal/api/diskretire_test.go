package api_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/diskretire"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
)

// retireRig is the API rig with the disk retirement service and two disks
// on host1: SER0001 (sda), hot, and SER0002 (sdb).
func retireRig(t *testing.T) *rig {
	t.Helper()
	r := newRig(t, nil)
	now := func() time.Time { return r.now }
	svc := &diskretire.Service{State: r.st, Store: r.db, Issues: r.eng, Now: now}
	if err := svc.Load(); err != nil {
		t.Fatal(err)
	}
	r.h = (&api.Server{State: r.st, Now: now, Engine: r.eng, DeleteNode: r.db.DeleteNode, Map: r.m, Retire: svc}).Handler()
	r.st.SetNodeInfo("host1", "host1", "", "server-status")
	r.st.EnsureNode("host1", "host", "server-status")
	for _, d := range []struct{ serial, dev, temp string }{{"SER0001", "sda", "70"}, {"SER0002", "sdb", "30"}} {
		comp := "disk-" + strings.ToLower(d.serial)
		r.st.SetItemMeta("host1", comp+"/disk_temperature", "server-status", state.Meta{Name: "host1 Disk " + d.dev + " Temperature", Kind: state.KindNumber})
		r.st.Observe(state.Observation{Node: "host1", Key: comp + "/disk_temperature", Source: "server-status", Raw: d.temp, At: r.now})
		r.st.Observe(state.Observation{Node: "host1", Key: comp + "/disk_serial", Source: "server-status", Raw: d.serial, At: r.now})
	}
	return r
}

type diskRow struct {
	ID       string
	Label    string
	Silent   bool
	Replaces []struct {
		Component, Serial, Device string
		RetiredAt                 time.Time
	}
}

func TestRetireDiskOverTheAPI(t *testing.T) {
	r := retireRig(t)
	if _, err := r.eng.CreateRule(engine.Rule{Name: "hot", Enabled: true, Selector: engine.Selector{Key: "disk-*/disk_temperature"},
		Raise: "[VALUE] > 60", RaiseFor: "0s", Clear: "[VALUE] < 50", ClearFor: "0s", Severity: engine.SevWarning}); err != nil {
		t.Fatal(err)
	}
	r.eng.Evaluate()
	open, _ := r.eng.Issues(false)
	var hot engine.Issue
	for _, p := range open {
		if p.ItemKey == "disk-ser0001/disk_temperature" {
			hot = p
		}
	}
	if hot.Title != "host1 Disk SER0001 (sda) Temperature at 70" {
		t.Fatalf("title %q", hot.Title)
	}
	rows := decode[[]diskRow](t, r.do("GET", "/api/disks?host=host1", ""))
	if len(rows) != 2 || rows[0].Label != "SER0001 (sda)" || rows[0].Silent {
		t.Fatalf("rows %+v", rows)
	}

	w := r.do("POST", "/api/disks/disk-ser0001/retire", `{"replacedBy":"disk-ser0002","note":"bay 3"}`)
	r.want(w, http.StatusOK)
	res := decode[struct {
		Retirement struct {
			Serial, ReplacedBySerial, Note string
		}
		ResolvedIssues []int64
	}](t, w)
	if res.Retirement.Serial != "SER0001" || res.Retirement.ReplacedBySerial != "SER0002" || res.Retirement.Note != "bay 3" ||
		len(res.ResolvedIssues) != 1 || res.ResolvedIssues[0] != hot.ID {
		t.Fatalf("answer %+v", res)
	}
	p, _ := r.eng.Issue(hot.ID)
	if p.State != engine.StateResolved || !strings.HasPrefix(p.Events[1].Text, "Disk removed by ") || !strings.HasSuffix(p.Events[1].Text, "; replaced by SER0002. bay 3") {
		t.Fatalf("issue %s %+v", p.State, p.Events)
	}
	rows = decode[[]diskRow](t, r.do("GET", "/api/disks?host=host1", ""))
	if len(rows) != 1 || rows[0].ID != "disk-ser0002" || len(rows[0].Replaces) != 1 || rows[0].Replaces[0].Serial != "SER0001" || rows[0].Replaces[0].Device != "sda" {
		t.Fatalf("rows after retire %+v", rows)
	}
	retired := decode[[]struct {
		Component, Serial, Device, Label, ReplacedBySerial string
	}](t, r.do("GET", "/api/disks/retired?host=host1", ""))
	if len(retired) != 1 || retired[0].Serial != "SER0001" || retired[0].Label != "SER0001 (was sda)" || retired[0].ReplacedBySerial != "SER0002" {
		t.Fatalf("retired %+v", retired)
	}
}

func TestRetireDiskWithoutReplacementAndRefusals(t *testing.T) {
	r := retireRig(t)
	r.want(r.do("POST", "/api/disks/disk-nosuch/retire", `{}`), http.StatusNotFound)
	r.want(r.do("POST", "/api/disks/disk-ser0001/retire", `{"replacedBy":"disk-nosuch"}`), http.StatusBadRequest)
	r.want(r.do("POST", "/api/disks/disk-ser0001/retire", `{"bogus":1}`), http.StatusBadRequest)
	w := r.do("POST", "/api/disks/disk-ser0001/retire", ``)
	r.want(w, http.StatusOK)
	if rows := decode[[]diskRow](t, r.do("GET", "/api/disks", "")); len(rows) != 1 {
		t.Fatalf("rows %+v", rows)
	}
}

func TestRetireDiskOffWithoutTheService(t *testing.T) {
	r := newRig(t, nil)
	r.want(r.do("POST", "/api/disks/disk-a/retire", `{}`), http.StatusServiceUnavailable)
	if got := decode[[]any](t, r.do("GET", "/api/disks/retired", "")); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestSilentDiskIsLabelledWas(t *testing.T) {
	r := retireRig(t)
	// SER0002 stops reporting; SER0001 and the host carry on.
	for i := 0; i < 12; i++ {
		r.now = r.now.Add(time.Minute)
		r.st.Observe(state.Observation{Node: "host1", Key: "disk-ser0001/disk_temperature", Source: "server-status", Raw: "40", At: r.now})
		r.st.Heartbeat("host1", r.now)
	}
	rows := decode[[]diskRow](t, r.do("GET", "/api/disks?host=host1", ""))
	got := map[string]diskRow{}
	for _, d := range rows {
		got[d.ID] = d
	}
	if !got["disk-ser0002"].Silent || got["disk-ser0002"].Label != "SER0002 (was sdb)" || got["disk-ser0001"].Silent {
		t.Fatalf("rows %+v", rows)
	}
}
