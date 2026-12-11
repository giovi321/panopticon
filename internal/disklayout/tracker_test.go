package disklayout_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/disklayout"
	"github.com/giovi321/panopticon/internal/docker"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

var t0 = time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)

type clock struct{ now time.Time }

func (c *clock) Now() time.Time          { return c.now }
func (c *clock) advance(d time.Duration) { c.now = c.now.Add(d) }

// fakeRepo counts writes.
type fakeRepo struct {
	mu      sync.Mutex
	rows    map[string]disklayout.Record
	puts    int
	deletes int
}

func newFakeRepo() *fakeRepo { return &fakeRepo{rows: map[string]disklayout.Record{}} }

func (f *fakeRepo) Layouts() ([]disklayout.Record, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []disklayout.Record
	for _, r := range f.rows {
		out = append(out, r)
	}
	return out, nil
}
func (f *fakeRepo) PutLayout(r disklayout.Record) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.puts++
	f.rows[r.Node] = r
	return nil
}
func (f *fakeRepo) DeleteLayout(node string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes++
	delete(f.rows, node)
	return nil
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// withAt returns body with its "at" replaced.
func withAt(t *testing.T, body []byte, at time.Time) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	m["at"] = at.Format(time.RFC3339)
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func newTracker(r disklayout.Repo, c *clock, log *slog.Logger) *disklayout.Tracker {
	return &disklayout.Tracker{Repo: r, State: state.New(c.Now, time.Hour), Now: c.Now, Log: log}
}

func TestTrackerWritesOnlyOnChange(t *testing.T) {
	c := &clock{now: t0}
	repo := newFakeRepo()
	tr := newTracker(repo, c, nil)
	body := fixture(t, "host1.json")

	tr.Topic("host1", body, false)
	if repo.puts != 1 {
		t.Fatalf("puts after first arrival: %d", repo.puts)
	}
	c.advance(10 * time.Minute)
	tr.Topic("host1", withAt(t, body, c.now), false)
	if repo.puts != 1 {
		t.Fatalf("republish wrote: %d puts", repo.puts)
	}
	l, ok := tr.Layout("host1")
	if !ok || !l.ReceivedAt.Equal(t0.Add(10*time.Minute)) {
		t.Fatalf("ReceivedAt %v ok=%v", l.ReceivedAt, ok)
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	m["omitted"] = 3
	changed, _ := json.Marshal(m)
	c.advance(10 * time.Minute)
	tr.Topic("host1", changed, false)
	if repo.puts != 2 {
		t.Fatalf("changed body did not write: %d puts", repo.puts)
	}
}

func TestTrackerIncompleteKeepsLastComplete(t *testing.T) {
	c := &clock{now: t0}
	tr := newTracker(newFakeRepo(), c, nil)
	full := fixture(t, "host1.json")
	tr.Topic("host1", full, false)

	p, err := disklayout.Parse(full)
	if err != nil {
		t.Fatal(err)
	}
	var blocks []disklayout.Device
	for _, d := range p.Devices {
		if !strings.HasPrefix(d.ID, "zfs:") {
			blocks = append(blocks, d)
		}
	}
	inc, _ := json.Marshal(map[string]any{
		"v": 1, "at": t0.Add(10 * time.Minute).Format(time.RFC3339), "complete": false,
		"error": "zpool status failed", "missing": []string{"zfs"},
		"devices": blocks, "mounts": p.Mounts,
	})
	c.advance(10 * time.Minute)
	tr.Topic("host1", inc, false)

	l, ok := tr.Layout("host1")
	if !ok {
		t.Fatal("no layout")
	}
	found := false
	for _, d := range l.Payload.Devices {
		if d.ID == "zfs:tank" {
			found = true
		}
	}
	if !found {
		t.Fatal("merged payload lost zfs:tank")
	}
	if l.Latest.Complete || l.Latest.Error != "zpool status failed" {
		t.Fatalf("latest %+v", l.Latest)
	}
	if !l.LastCompleteAt.Equal(t0) {
		t.Fatalf("LastCompleteAt %v", l.LastCompleteAt)
	}
	if !reflect.DeepEqual(l.Payload.ZFSDevices, p.ZFSDevices) || len(p.ZFSDevices) == 0 {
		t.Fatalf("zfs_devices not taken from the last complete payload: %+v", l.Payload.ZFSDevices)
	}
	if !l.ReceivedAt.Equal(c.now) {
		t.Fatalf("ReceivedAt %v", l.ReceivedAt)
	}
}

func TestTrackerRestart(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	c := &clock{now: t0.Add(123 * time.Millisecond)}
	tr := newTracker(st, c, nil)
	full := fixture(t, "host1.json")
	tr.Topic("host1", full, false)
	c.advance(10 * time.Minute)
	tr.Topic("host1", []byte(`{"v":1,"at":"2026-12-10T08:10:00Z","complete":false,"error":"lsblk failed"}`), false)
	tr.Topic("vm1", fixture(t, "vm1.json"), false)
	want, _ := tr.Layout("host1")

	tr2 := newTracker(st, c, nil)
	if err := tr2.Load(); err != nil {
		t.Fatal(err)
	}
	got, ok := tr2.Layout("host1")
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("reloaded\n got %+v\nwant %+v", got, want)
	}
	if !got.LastCompleteAt.Equal(t0) {
		t.Fatalf("LastCompleteAt %v", got.LastCompleteAt)
	}
	if n := tr2.Nodes(); !reflect.DeepEqual(n, []string{"host1", "vm1"}) {
		t.Fatalf("nodes %v", n)
	}
}

func TestTrackerUnreadableWarnsOnce(t *testing.T) {
	c := &clock{now: t0}
	var buf bytes.Buffer
	tr := newTracker(newFakeRepo(), c, slog.New(slog.NewTextHandler(&buf, nil)))
	warns := func() int { return strings.Count(buf.String(), "storage layout payload not readable") }
	bad := []byte(`{"v":2}`)

	tr.Topic("host1", bad, false)
	c.advance(time.Minute)
	tr.Topic("host1", []byte(`not json`), false)
	if warns() != 1 {
		t.Fatalf("warnings after two bad payloads: %d\n%s", warns(), buf.String())
	}
	if !strings.Contains(buf.String(), "node=host1") || !strings.Contains(buf.String(), "err=") {
		t.Fatalf("log fields: %s", buf.String())
	}
	c.advance(11 * time.Minute)
	tr.Topic("host1", bad, false)
	if warns() != 2 {
		t.Fatalf("warnings after the window: %d", warns())
	}
	if docker.TopicWarnEvery != 10*time.Minute {
		t.Fatal("window changed")
	}
	// Empty payload is ignored without a warning.
	tr.Topic("host1", nil, true)
	if warns() != 2 {
		t.Fatal("empty payload warned")
	}
	if _, ok := tr.Layout("host1"); ok {
		t.Fatal("unreadable payload stored")
	}
}

func TestTrackerForget(t *testing.T) {
	c := &clock{now: t0}
	repo := newFakeRepo()
	tr := newTracker(repo, c, nil)
	tr.Topic("host1", fixture(t, "host1.json"), false)
	tr.Forget("host1")
	if _, ok := tr.Layout("host1"); ok {
		t.Fatal("layout kept")
	}
	if len(repo.rows) != 0 || repo.deletes != 1 {
		t.Fatalf("rows %d deletes %d", len(repo.rows), repo.deletes)
	}
	if len(tr.Nodes()) != 0 {
		t.Fatal("node kept")
	}
}

func TestTrackerAsOf(t *testing.T) {
	c := &clock{now: t0}
	tr := newTracker(newFakeRepo(), c, nil)
	body := fixture(t, "host1.json")

	past := t0.Add(-5 * time.Minute)
	tr.Topic("host1", withAt(t, body, past), false)
	l, _ := tr.Layout("host1")
	if !l.AsOf.Equal(past) || !l.ReceivedAt.Equal(t0) {
		t.Fatalf("past: AsOf %v ReceivedAt %v", l.AsOf, l.ReceivedAt)
	}
	// Same content, new at: AsOf and Latest follow the arrival.
	c.advance(10 * time.Minute)
	tr.Topic("host1", withAt(t, body, c.now), false)
	l, _ = tr.Layout("host1")
	if !l.AsOf.Equal(c.now) || !l.Latest.At.Equal(c.now) {
		t.Fatalf("republish: AsOf %v Latest.At %v", l.AsOf, l.Latest.At)
	}
	// An at two minutes ahead is not believed.
	c.advance(10 * time.Minute)
	tr.Topic("host1", withAt(t, body, c.now.Add(2*time.Minute)), false)
	l, _ = tr.Layout("host1")
	if !l.AsOf.Equal(c.now) {
		t.Fatalf("future: AsOf %v want %v", l.AsOf, c.now)
	}
}

func TestTrackerCompleteRepublishMovesLastComplete(t *testing.T) {
	c := &clock{now: t0}
	tr := newTracker(newFakeRepo(), c, nil)
	body := fixture(t, "host1.json")
	tr.Topic("host1", body, false)
	c.advance(10 * time.Minute)
	tr.Topic("host1", withAt(t, body, c.now), false)
	c.advance(10 * time.Minute)
	tr.Topic("host1", []byte(`{"v":1,"complete":false,"error":"lsblk failed"}`), false)
	l, _ := tr.Layout("host1")
	if !l.LastCompleteAt.Equal(t0.Add(10 * time.Minute)) {
		t.Fatalf("LastCompleteAt %v", l.LastCompleteAt)
	}
}

func TestTrackerRepublishAfterLoadDoesNotWrite(t *testing.T) {
	c := &clock{now: t0}
	repo := newFakeRepo()
	body := fixture(t, "host1.json")
	newTracker(repo, c, nil).Topic("host1", body, false)
	if repo.puts != 1 {
		t.Fatalf("puts %d", repo.puts)
	}
	tr := newTracker(repo, c, nil)
	if err := tr.Load(); err != nil {
		t.Fatal(err)
	}
	c.advance(10 * time.Minute)
	tr.Topic("host1", withAt(t, body, c.now), false)
	if repo.puts != 1 {
		t.Fatalf("republish after Load wrote: %d puts", repo.puts)
	}
	if l, _ := tr.Layout("host1"); !l.ReceivedAt.Equal(c.now) {
		t.Fatalf("ReceivedAt %v", l.ReceivedAt)
	}
}

func TestTrackerForgetThenSamePayloadWritesAgain(t *testing.T) {
	c := &clock{now: t0}
	repo := newFakeRepo()
	tr := newTracker(repo, c, nil)
	body := fixture(t, "host1.json")
	tr.Topic("host1", body, false)
	tr.Forget("host1")
	tr.Topic("host1", body, false)
	if repo.puts != 2 || len(repo.rows) != 1 {
		t.Fatalf("puts %d rows %d", repo.puts, len(repo.rows))
	}
	if _, ok := tr.Layout("host1"); !ok {
		t.Fatal("layout missing after the same payload")
	}
}
