package store

import (
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/config"
)

// retentionFix stores gate decisions of different ages for the pruning tests.
type retentionFix struct {
	t *testing.T
	s *Store
}

func (f *retentionFix) decision(fp string, at time.Time, decision string, hold bool) (issue, delivery, id int64) {
	f.t.Helper()
	iss, ev := gateIssue(f.t, f.s, fp, 0)
	until := at.Add(150 * time.Second)
	rows := gatedRowsAt(f.t, f.s, iss, ev, at, until, "tg")
	status := channels.StatusPending
	if hold {
		status = channels.StatusHeld
	}
	if n, err := f.s.DecideGated([]int64{rows["tg"]}, channels.NewGateDecision{EventID: ev, IssueID: iss, Channels: []string{"tg"},
		Decision: decision, Reason: "r " + fp, Source: channels.GateSourceAI}, status, at); err != nil || n != 1 {
		f.t.Fatalf("decide %s: %d %v", fp, n, err)
	}
	ds, err := f.s.GateDecisions(channels.GateFilter{IssueID: iss, Limit: 1})
	if err != nil || len(ds) == 0 {
		f.t.Fatalf("decision %s: %v %v", fp, ds, err)
	}
	return iss, rows["tg"], ds[0].ID
}

func gatedRowsAt(t *testing.T, s *Store, issueID, eventID int64, at, until time.Time, chans ...string) map[string]int64 {
	t.Helper()
	var ds []channels.NewDelivery
	for _, c := range chans {
		ds = append(ds, channels.NewDelivery{IssueID: issueID, EventID: eventID, Channel: c, Kind: "raised", Status: channels.StatusGated, GateUntil: until})
	}
	if err := s.CommitDispatch(eventID, ds, nil, nil, nil, at); err != nil {
		t.Fatal(err)
	}
	return deliveryIDs(t, s, issueID)
}

func (f *retentionFix) exists(id int64) bool {
	f.t.Helper()
	return countRows(f.t, f.s, `SELECT count(*) FROM gate_decisions WHERE id = ?`, id) == 1
}

func TestGateRetentionPrunesOldDecisions(t *testing.T) {
	s := openTemp(t)
	f := &retentionFix{t, s}
	now := gateT0
	old := now.AddDate(0, 0, -500)
	cutoff := now.AddDate(0, 0, -400)

	// An old notify with feedback: pruned with its feedback.
	_, _, oldNotify := f.decision("old-notify", old, channels.GateNotify, false)
	if _, err := s.AddGateFeedback(channels.NewGateFeedback{DecisionID: oldNotify, Verdict: channels.VerdictUseful, Origin: channels.FeedbackOwner, Via: "ui"}, old); err != nil {
		t.Fatal(err)
	}
	// A recent notify with feedback: kept.
	_, _, newNotify := f.decision("new-notify", now.Add(-time.Hour), channels.GateNotify, false)
	if _, err := s.AddGateFeedback(channels.NewGateFeedback{DecisionID: newNotify, Verdict: channels.VerdictNoise, Origin: channels.FeedbackOwner, Via: "ui"}, now); err != nil {
		t.Fatal(err)
	}
	// An old hold its delivery is still held on: kept, however old.
	_, _, heldStill := f.decision("held-still", old, channels.GateHold, true)
	// An old hold released by a recent decision: the release is kept, so the hold stays.
	issRel, _, holdOfRecentRelease := f.decision("recent-release", old, channels.GateHold, true)
	if n, err := s.ReleaseHeldOf([]int64{holdOfRecentRelease}, channels.NewGateDecision{Decision: channels.GateNotify, Reason: "(released by you)", Source: channels.GateSourceReleased}, now.Add(-time.Hour)); err != nil || n != 1 {
		t.Fatalf("release: %d %v", n, err)
	}
	// An old hold released long ago: both go, the release first and the hold on the next pass.
	issOld, _, holdOfOldRelease := f.decision("old-release", old, channels.GateHold, true)
	if n, err := s.ReleaseHeldOf([]int64{holdOfOldRelease}, channels.NewGateDecision{Decision: channels.GateNotify, Reason: "(released by you)", Source: channels.GateSourceReleased}, old.Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("release: %d %v", n, err)
	}

	n, err := s.PruneStore("gate", cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Errorf("pruned %d decisions, want 3 (old notify, old release, its hold)", n)
	}
	for _, c := range []struct {
		name string
		id   int64
		keep bool
	}{
		{"old notify", oldNotify, false}, {"recent notify", newNotify, true}, {"hold still held", heldStill, true},
		{"hold with a recent release", holdOfRecentRelease, true}, {"hold with an old release", holdOfOldRelease, false},
	} {
		if got := f.exists(c.id); got != c.keep {
			t.Errorf("%s: kept %v, want %v", c.name, got, c.keep)
		}
	}
	if rel, _ := s.GateDecisions(channels.GateFilter{IssueID: issRel}); len(rel) != 2 {
		t.Errorf("issue with the recent release has %d decisions, want 2", len(rel))
	}
	if rel, _ := s.GateDecisions(channels.GateFilter{IssueID: issOld}); len(rel) != 0 {
		t.Errorf("issue with the old release has %d decisions, want 0", len(rel))
	}
	if n := countRows(t, s, `SELECT count(*) FROM gate_feedback WHERE decision_id = ?`, oldNotify); n != 0 {
		t.Errorf("feedback of a pruned decision left: %d", n)
	}
	if n := countRows(t, s, `SELECT count(*) FROM gate_feedback WHERE decision_id = ?`, newNotify); n != 1 {
		t.Errorf("feedback of a kept decision: %d, want 1", n)
	}
	// A second run finds nothing.
	if n, err := s.PruneStore("gate", cutoff); err != nil || n != 0 {
		t.Errorf("second run: %d %v", n, err)
	}
	// Nothing is pruned when nothing is old enough.
	if n, err := s.PruneStore("gate", now.AddDate(-5, 0, 0)); err != nil || n != 0 {
		t.Errorf("early cutoff: %d %v", n, err)
	}
}

func TestGateRetentionKeyAndDefault(t *testing.T) {
	var c config.Config
	if got := RetentionPolicy(c)["gate"]; got != 0 {
		t.Errorf("unset gate_days: %v, want keep everything", got)
	}
	d := 400
	c.Storage.Retention.GateDays = &d
	if got := RetentionPolicy(c)["gate"]; got != 400*24*time.Hour {
		t.Errorf("400 days: %v", got)
	}
	z := 0
	c.Storage.Retention.GateDays = &z
	if got := RetentionPolicy(c)["gate"]; got != 0 {
		t.Errorf("0 days: %v, want keep everything", got)
	}
	s := openTemp(t)
	infos, err := s.DataStores()
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range infos {
		if i.ID == "gate" {
			if i.RetentionKey != "storage.retention.gate_days" || len(i.Tables) != 2 || i.Label != "Notification gate" {
				t.Errorf("gate store: %+v", i)
			}
			return
		}
	}
	t.Fatal("no gate store on the data page")
}

func TestTelegramActionsPrunedAfterExpiry(t *testing.T) {
	s := openTemp(t)
	now := gateT0
	mint := func(delivery int64, expires time.Time) string {
		tok, err := s.MintAction(channels.TelegramAction{Action: channels.ActionAck, Channel: "tg", IssueID: 1, DeliveryID: delivery, Created: expires.Add(-time.Hour), Expires: expires})
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	gone := mint(1, now.AddDate(0, 0, -31))
	justExpired := mint(2, now.AddDate(0, 0, -29))
	live := mint(3, now.Add(time.Hour))

	if got := RetentionPolicy(config.Config{})["telegram_actions"]; got != 30*24*time.Hour {
		t.Fatalf("telegram_actions retention %v, want 30 days after expiry", got)
	}
	n, err := s.PruneStore("telegram_actions", now.Add(-30*24*time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("pruned %d %v, want 1", n, err)
	}
	for tok, want := range map[string]int{gone: 0, justExpired: 1, live: 1} {
		if got := countRows(t, s, `SELECT count(*) FROM telegram_actions WHERE token = ?`, tok); got != want {
			t.Errorf("token %s: %d rows, want %d", tok, got, want)
		}
	}
}

func TestGateFeedbackForBatches(t *testing.T) {
	s := openTemp(t)
	f := &retentionFix{t, s}
	_, _, a := f.decision("a", gateT0, channels.GateNotify, false)
	_, _, b := f.decision("b", gateT0, channels.GateNotify, false)
	_, _, c := f.decision("c", gateT0, channels.GateNotify, false)
	for _, v := range []struct {
		id      int64
		verdict string
	}{{a, channels.VerdictUseful}, {a, channels.VerdictNoise}, {b, channels.VerdictUseful}} {
		if _, err := s.AddGateFeedback(channels.NewGateFeedback{DecisionID: v.id, Verdict: v.verdict, Origin: channels.FeedbackOwner}, gateT0); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.GateFeedbackFor([]int64{a, b, c})
	if err != nil {
		t.Fatal(err)
	}
	if len(got[a]) != 2 || got[a][0].Verdict != channels.VerdictUseful || got[a][1].Verdict != channels.VerdictNoise || len(got[b]) != 1 || len(got[c]) != 0 {
		t.Fatalf("%+v", got)
	}
	if m, err := s.GateFeedbackFor(nil); err != nil || len(m) != 0 {
		t.Fatalf("empty: %v %v", m, err)
	}
}

func TestTelegramActionsOldestIsTheOldestRow(t *testing.T) {
	s := openTemp(t)
	created := gateT0.Add(-48 * time.Hour)
	if _, err := s.MintAction(channels.TelegramAction{Action: channels.ActionAck, Channel: "tg", DeliveryID: 1, Created: created, Expires: gateT0}); err != nil {
		t.Fatal(err)
	}
	infos, _ := s.DataStores()
	for _, i := range infos {
		if i.ID == "telegram_actions" && i.Oldest != created.UTC().Format(time.RFC3339) {
			t.Errorf("oldest %q, want %q", i.Oldest, created.UTC().Format(time.RFC3339))
		}
	}
}
