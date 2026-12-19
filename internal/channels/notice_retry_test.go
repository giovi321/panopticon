package channels_test

import (
	"errors"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
)

func noticeStatuses(t *testing.T, r *rig) []string {
	t.Helper()
	ns, err := r.db.Notices()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range ns {
		out = append(out, n.Status)
	}
	return out
}

func TestNoticeTransientFailureIsRetriedThenSent(t *testing.T) {
	r := newRig(t)
	f := &fake{fail: 1}
	o := r.outbox(spec("ch", f, true, "all"))
	if err := o.NoticeTo("", []string{"ch"}, channels.KindWebhookForward, "Recorder", "text", "n:1"); err != nil {
		t.Fatal(err)
	}
	step(t, o, "ch")
	if got := noticeStatuses(t, r); len(got) != 1 || got[0] != channels.StatusPending {
		t.Fatalf("after a transient failure: %v, want one pending notice", got)
	}
	if f.tries != 1 || f.kinds() != "" {
		t.Fatalf("tries %d sent %q", f.tries, f.kinds())
	}
	r.now = r.now.Add(time.Hour)
	step(t, o, "ch")
	if got := noticeStatuses(t, r); len(got) != 1 || got[0] != channels.StatusSent {
		t.Fatalf("after the retry: %v, want one sent notice", got)
	}
	if f.kinds() != channels.KindWebhookForward {
		t.Fatalf("sent %q", f.kinds())
	}
}

func TestNoticePermanentFailureIsNotRetried(t *testing.T) {
	r := newRig(t)
	f := &fake{err: channels.Permanent(errors.New("chat not found"))}
	o := r.outbox(spec("ch", f, true, "all"))
	if err := o.NoticeTo("", []string{"ch"}, channels.KindWebhookForward, "Recorder", "text", "n:1"); err != nil {
		t.Fatal(err)
	}
	step(t, o, "ch")
	if got := noticeStatuses(t, r); len(got) != 1 || got[0] != channels.StatusFailed {
		t.Fatalf("%v, want one failed notice", got)
	}
	r.now = r.now.Add(time.Hour)
	step(t, o, "ch")
	if f.tries != 1 {
		t.Fatalf("a permanent failure was tried %d times", f.tries)
	}
}

func TestNoticeFailsAfterMaxAttempts(t *testing.T) {
	r := newRig(t)
	f := &fake{err: errors.New("channel down")}
	o := r.outbox(spec("ch", f, true, "all"))
	if err := o.SetBackoff(channels.Backoff{Base: time.Second, Max: time.Second, MaxAttempts: 2}); err != nil {
		t.Fatal(err)
	}
	if err := o.NoticeTo("", []string{"ch"}, channels.KindWebhookForward, "Recorder", "text", "n:1"); err != nil {
		t.Fatal(err)
	}
	step(t, o, "ch")
	if got := noticeStatuses(t, r); len(got) != 1 || got[0] != channels.StatusPending {
		t.Fatalf("after attempt 1: %v", got)
	}
	r.now = r.now.Add(time.Hour)
	step(t, o, "ch")
	if got := noticeStatuses(t, r); len(got) != 1 || got[0] != channels.StatusFailed {
		t.Fatalf("after attempt 2 of 2: %v, want failed", got)
	}
}
