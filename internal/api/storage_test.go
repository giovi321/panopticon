package api_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/disklayout"
	"github.com/giovi321/panopticon/internal/state"
)

// storageRig is a rig whose server also serves a disk layout tracker that
// holds host1 (the shared payload fixture) and an agent-only host3.
func storageRig(t *testing.T) *rig {
	t.Helper()
	r := newRig(t, nil)
	now := func() time.Time { return r.now }
	tr := &disklayout.Tracker{State: r.st, Now: now}
	obs := func(node, key, raw string) {
		r.st.Observe(state.Observation{Node: node, Key: key, Source: "mqtt", Raw: raw, At: r.now})
	}
	obs("host1", "disk-ser0001/disk_health", "false")
	obs("host1", "disk-ser0001/disk_serial", "SER0001")
	obs("host1", "raid-md0/raid_state", "active")
	b, err := os.ReadFile("../disklayout/testdata/host1.json")
	if err != nil {
		t.Fatal(err)
	}
	tr.Topic("host1", b, false)
	r.st.SetAgentManifest("host3", state.AgentManifest{Version: "1.4.1", Hostname: "host3", Kind: "host", At: r.now})
	srv := &api.Server{State: r.st, Now: now, Engine: r.eng, Storage: tr}
	r.h = srv.Handler()
	return r
}

func TestStorageList(t *testing.T) {
	r := storageRig(t)
	got := decode[[]disklayout.Summary](t, r.do("GET", "/api/storage", ""))
	if len(got) != 2 {
		t.Fatalf("summaries %+v", got)
	}
	by := map[string]disklayout.Summary{}
	for _, s := range got {
		by[s.Node] = s
	}
	if !by["host1"].Reported || by["host3"].Reported {
		t.Errorf("reported: %+v", by)
	}
}

func TestStorageHost(t *testing.T) {
	r := storageRig(t)
	w := r.do("GET", "/api/storage/host1", "")
	r.want(w, 200)
	h := decode[disklayout.Host](t, w)
	if len(h.Stacks) != 4 || h.AsOf.IsZero() {
		t.Errorf("host1: %d stacks, asOf %v", len(h.Stacks), h.AsOf)
	}
	w = r.do("GET", "/api/storage/nope", "")
	r.want(w, 404)
	if !strings.Contains(w.Body.String(), `"unknown node"`) {
		t.Errorf("404 body %q", w.Body.String())
	}
}

func TestStorageDetail(t *testing.T) {
	r := storageRig(t)
	hosts := decode[[]disklayout.Host](t, r.do("GET", "/api/storage?detail=1", ""))
	sums := decode[[]disklayout.Summary](t, r.do("GET", "/api/storage", ""))
	if len(hosts) != len(sums) || len(hosts) != 2 {
		t.Fatalf("hosts %d summaries %d", len(hosts), len(sums))
	}
	for i := range hosts {
		if hosts[i].Node != sums[i].Node {
			t.Errorf("order differs at %d: %s vs %s", i, hosts[i].Node, sums[i].Node)
		}
		if hosts[i].Node == "host1" && len(hosts[i].Stacks) == 0 {
			t.Errorf("host1 detail has no stacks")
		}
	}
}

func TestStorageOff(t *testing.T) {
	r := newRig(t, nil)
	w := r.do("GET", "/api/storage", "")
	r.want(w, 200)
	if strings.TrimSpace(w.Body.String()) != "[]" {
		t.Errorf("body %q", w.Body.String())
	}
	r.want(r.do("GET", "/api/storage/host1", ""), 404)
}

func TestDisksHolds(t *testing.T) {
	r := storageRig(t)
	rows := decode[[]struct{ ID, Host, Holds string }](t, r.do("GET", "/api/disks", ""))
	var found bool
	for _, row := range rows {
		if row.ID == "disk-ser0001" && row.Host == "host1" {
			found = true
			if row.Holds != "md0 raid1 /" {
				t.Errorf("holds %q", row.Holds)
			}
		}
	}
	if !found {
		t.Fatalf("no disk row: %+v", rows)
	}
}
