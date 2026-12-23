package api_test

import (
	"encoding/json"
	"testing"

	"github.com/giovi321/panopticon/internal/state"
)

func TestDisksList(t *testing.T) {
	r := newRig(t, nil)
	obs := func(node, key, v string) {
		r.st.Observe(state.Observation{Node: node, Key: key, Source: "server-status", Raw: v, At: r.now})
	}
	obs("orion", "disk-a/disk_temperature", "34")
	obs("orion", "disk-a/disk_rotation", "SSD")
	obs("orion", "disk-b/disk_pending_sectors", "2")
	obs("kestrel", "disk-c/disk_health", "ON")
	obs("kestrel", "cpu_usage", "4")
	type d struct {
		ID, Host string
		Score    int
		Reasons  []struct {
			Label  string
			Points int
		}
		SelfTest *struct{ Status string }
	}
	all := decode[[]d](t, r.do("GET", "/api/disks", ""))
	if len(all) != 3 || all[0].ID != "disk-c" || all[0].Score != 5 || all[1].ID != "disk-b" || all[1].Score != 78 || all[2].Score != 100 {
		t.Fatalf("disks %+v", all)
	}
	if all[2].Reasons == nil || all[1].SelfTest != nil {
		t.Errorf("reasons or self-test %+v", all)
	}
	one := decode[[]d](t, r.do("GET", "/api/disks?host=orion", ""))
	if len(one) != 2 {
		t.Fatalf("one host %+v", one)
	}
	if none := decode[[]d](t, r.do("GET", "/api/disks?host=nope", "")); none == nil || len(none) != 0 {
		t.Fatalf("no disks must be an empty list: %+v", none)
	}
}

func TestDisksSkipVirtualAndLabelCharset(t *testing.T) {
	r := newRig(t, nil)
	obs := func(key, v string) {
		r.st.Observe(state.Observation{Node: "orion", Key: key, Source: "server-status", Raw: v, At: r.now})
	}
	obs("disk-a/disk_temperature", "46")
	obs("disk-a/disk_rotation", "7200 rpm")
	obs("disk-nbd0/disk_rotation", "SSD")
	w := r.do("GET", "/api/disks", "")
	if ct := w.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("content type %q", ct)
	}
	var rows []struct {
		ID      string
		Reasons []struct{ Label string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != "disk-a" || len(rows[0].Reasons) != 1 || rows[0].Reasons[0].Label != "46 °C" {
		t.Fatalf("rows %+v", rows)
	}
}

func TestDisksListsVirtualDisksWithoutScoreFields(t *testing.T) {
	r := newRig(t, nil)
	obs := func(key, v string) {
		r.st.Observe(state.Observation{Node: "guest1", Key: key, Source: "server-status", Raw: v, At: r.now})
	}
	obs("disk-ser0001/disk_model", "ST4000VN008-2DR166")
	obs("disk-ser0001/disk_temperature", "34")
	obs("disk-ser0002/disk_model", "QEMU HARDDISK")
	obs("disk-ser0002/disk_serial", "SER0002")
	obs("disk-ser0002/disk_temperature", "40")
	var rows []map[string]any
	if err := json.Unmarshal(r.do("GET", "/api/disks", "").Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0]["id"] != "disk-ser0001" || rows[1]["id"] != "disk-ser0002" {
		t.Fatalf("rows %+v", rows)
	}
	if _, has := rows[0]["virtual"]; has {
		t.Errorf("physical row has a virtual field: %+v", rows[0])
	}
	if rows[1]["virtual"] != true || rows[1]["model"] != "QEMU HARDDISK" || rows[1]["label"] == "" {
		t.Errorf("virtual row %+v", rows[1])
	}
	for _, k := range []string{"score", "reasons", "temperature", "failed", "selfTest", "smartTests", "verdict", "last_test", "scoreItem"} {
		if _, has := rows[1][k]; has {
			t.Errorf("virtual row has %q: %+v", k, rows[1])
		}
	}
}
