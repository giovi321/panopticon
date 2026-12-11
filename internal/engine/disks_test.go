package engine_test

import (
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/disks"
)

// The seeded "Disk health low" rule raises on the derived score item the
// disks service writes, turns critical below 30 and closes when the score
// recovers.
func TestDiskHealthLowRule(t *testing.T) {
	e := newEnv(t)
	svc := &disks.Service{State: e.st}
	pub := func(pending string) {
		e.feed("orion", "disk-wd1/disk_pending_sectors", pending)
		e.feed("orion", "disk-wd1/disk_media_errors", "0")
		svc.Update()
		e.eng.Evaluate()
	}
	tick := func(d time.Duration, pending string) {
		for end := e.now.Add(d); e.now.Before(end); {
			e.now = e.now.Add(step)
			pub(pending)
		}
	}
	pub("0")
	tick(10*time.Minute, "0")
	if len(e.issues(true)) != 0 {
		t.Fatalf("a healthy disk raised: %+v", e.issues(true))
	}
	// 5 pending sectors cost 28: score 72, above the rule's 60.
	tick(10*time.Minute, "5")
	if len(e.issues(true)) != 0 {
		t.Fatalf("score 72 raised: %+v", e.issues(true))
	}
	// Failed sectors on top: pending 100 costs 45, score 55.
	tick(6*time.Minute, "100")
	ps := e.issues(false)
	if len(ps) != 1 || ps[0].Severity != "warning" || ps[0].Title != "ORION Disk wd1 health score at 55" && ps[0].Title != "orion disk-wd1 health score at 55" {
		t.Fatalf("after 6 min below 60: %+v", ps)
	}
	tick(10*time.Minute, "0")
	if len(e.issues(false)) != 0 {
		t.Fatalf("still open after recovery: %+v", e.issues(false))
	}
}
