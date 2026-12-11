package engine_test

import (
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

func TestStorageIssueTitle(t *testing.T) {
	e := newEnv(t)
	e.st.EnsureNode("host1", "host", "test")
	e.st.SetNodeInfo("host1", "host1", "", "test")
	const key = "disk-ser0004/zfs_device_errors"
	feed := func(v string) {
		e.st.Observe(state.Observation{Node: "host1", Key: key, Source: "disklayout", Raw: v, Kind: state.KindNumber, At: e.now})
		e.st.SetItemAttributes("host1", key, "disklayout", []byte(`{"title":"Disk sdd: 12 ZFS errors (tank mirror-0)"}`))
	}
	if !e.eng.AcknowledgedAt("host1", key).IsZero() {
		t.Fatal("acknowledged before any issue")
	}
	feed("12")
	e.eng.Evaluate()
	ps := e.issues(false)
	if len(ps) != 1 || ps[0].Title != "host1 Disk sdd: 12 ZFS errors (tank mirror-0)" || ps[0].Severity != "warning" {
		t.Fatalf("issues %+v", ps)
	}
	if !e.eng.AcknowledgedAt("host1", key).IsZero() {
		t.Fatal("acknowledged before Acknowledge")
	}
	e.now = e.now.Add(time.Minute)
	if _, err := e.eng.Acknowledge(ps[0].ID); err != nil {
		t.Fatal(err)
	}
	if got := e.eng.AcknowledgedAt("host1", key); !got.Equal(e.now) {
		t.Fatalf("AcknowledgedAt %v want %v", got, e.now)
	}
	if !e.eng.AcknowledgedAt("host1", "other/key").IsZero() {
		t.Fatal("another key answered")
	}
}
