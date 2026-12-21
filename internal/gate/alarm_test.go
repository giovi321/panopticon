package gate

import (
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

func (b *bsRig) holds(n int, every time.Duration) {
	b.t.Helper()
	for i := 0; i < n; i++ {
		b.held(engine.SevWarning, "tg")
		b.advance(every)
	}
}

func TestAlarmAtEleventhHoldNotTenth(t *testing.T) {
	b := newBackstops(t)
	start := b.now
	b.noLate()
	b.holds(10, time.Minute)
	b.tick()
	if len(b.notices.sent) != 0 {
		t.Fatalf("alarm at 10 holds in an hour: %+v", b.notices.sent)
	}
	b.holds(1, 0)
	b.tick()
	if len(b.notices.sent) != 1 {
		t.Fatalf("%d notices at the eleventh hold, want 1", len(b.notices.sent))
	}
	n := b.notices.sent[0]
	if n.kind != channels.KindGateAlarm || n.title != "Gate held 11 events in the last hour" || len(n.to) != 0 {
		t.Errorf("notice %+v", n)
	}
	if want := "gate-alarm:" + itoa(start.Truncate(time.Hour).UnixMilli()); n.ref != want {
		t.Errorf("ref %q, want %q", n.ref, want)
	}
	if lines := strings.Count(n.body, "\n") + 1; lines != 11 || !strings.Contains(n.body, "disk-0001 review failed: sibling noise") {
		t.Errorf("body has %d lines, want 11 with title and reason:\n%s", lines, n.body)
	}
	// Holds older than an hour do not count.
	b2 := newBackstops(t)
	b2.noLate()
	b2.holds(11, 6*time.Minute) // spread over 66 minutes
	b2.tick()
	if len(b2.notices.sent) != 0 {
		t.Errorf("alarm for 11 holds over 66 minutes: %+v", b2.notices.sent)
	}
}

func TestAlarmOncePer6h(t *testing.T) {
	b := newBackstops(t)
	b.noLate()
	b.holds(11, 0)
	b.tick()
	first := b.now
	if len(b.notices.sent) != 1 {
		t.Fatalf("%d notices, want 1", len(b.notices.sent))
	}
	b.at(first.Add(6*time.Hour - time.Hour))
	b.holds(11, 0)
	b.bs = b.restart()
	b.at(first.Add(6*time.Hour - time.Second))
	b.tick()
	if len(b.notices.sent) != 1 {
		t.Fatalf("%d notices before 6 h, want 1", len(b.notices.sent))
	}
	b.at(first.Add(6 * time.Hour))
	b.tick()
	if len(b.notices.sent) != 2 {
		t.Fatalf("%d notices at 6 h, want 2", len(b.notices.sent))
	}
}

// A notice that could not be queued is tried again at the next tick.
func TestAlarmRetriedWhenNotQueued(t *testing.T) {
	b := newBackstops(t)
	b.noLate()
	b.holds(11, 0)
	b.notices.err = errTest
	b.tick()
	b.notices.err = nil
	b.tick()
	if len(b.notices.sent) != 1 {
		t.Errorf("%d notices after a failed queue, want 1", len(b.notices.sent))
	}
}
