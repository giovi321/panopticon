package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

type fakeOldStore struct {
	meta map[string]string
	ids  []int64
}

func (f *fakeOldStore) MetaDone(k string) (bool, error) { _, ok := f.meta[k]; return ok, nil }
func (f *fakeOldStore) SetMeta(k, v string) error       { f.meta[k] = v; return nil }
func (f *fakeOldStore) UnresolvedIssueIDs() ([]int64, error) {
	return f.ids, nil
}

type fakeOldPub struct {
	topics []string
	err    error
}

func (p *fakeOldPub) Publish(topic string, payload []byte, retained bool) error {
	if p.err != nil {
		return p.err
	}
	if payload != nil || !retained {
		return errors.New("not an empty retained message")
	}
	p.topics = append(p.topics, topic)
	return nil
}

func TestClearOldIssueTopicsOnce(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	yes := func() bool { return true }
	db := &fakeOldStore{meta: map[string]string{}, ids: []int64{3, 9}}
	pub := &fakeOldPub{}
	if err := clearOldIssueTopics(context.Background(), db, pub, yes, "homelab", time.Hour, log); err != nil {
		t.Fatal(err)
	}
	if len(pub.topics) != 2 || pub.topics[0] != "homelab/problems/3" || pub.topics[1] != "homelab/problems/9" {
		t.Fatalf("topics %v", pub.topics)
	}
	if _, err := time.Parse(time.RFC3339, db.meta[oldTopicsKey]); err != nil {
		t.Fatalf("key %q: %v", db.meta[oldTopicsKey], err)
	}

	// Second call: key set, nothing published.
	if err := clearOldIssueTopics(context.Background(), db, pub, yes, "homelab", time.Hour, log); err != nil {
		t.Fatal(err)
	}
	if len(pub.topics) != 2 {
		t.Fatalf("second call published: %v", pub.topics)
	}

	// Failing publisher: key stays unset.
	db2 := &fakeOldStore{meta: map[string]string{}, ids: []int64{3}}
	bad := &fakeOldPub{err: errors.New("down")}
	if err := clearOldIssueTopics(context.Background(), db2, bad, yes, "homelab", time.Hour, log); err != nil {
		t.Fatal(err)
	}
	if _, ok := db2.meta[oldTopicsKey]; ok {
		t.Fatal("key set after failed publish")
	}

	// Not connected and context cancelled: returns without publishing.
	db3 := &fakeOldStore{meta: map[string]string{}, ids: []int64{3}}
	p3 := &fakeOldPub{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := clearOldIssueTopics(ctx, db3, p3, func() bool { return false }, "homelab", time.Hour, log); err != nil {
		t.Fatal(err)
	}
	if len(p3.topics) != 0 || len(db3.meta) != 0 {
		t.Fatalf("published while disconnected: %v %v", p3.topics, db3.meta)
	}
}

func TestClearOldIssueTopicsWaitsForBroker(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db := &fakeOldStore{meta: map[string]string{}, ids: []int64{3, 9}}
	pub := &fakeOldPub{}
	calls := 0
	connected := func() bool { calls++; return calls > 2 }
	if err := clearOldIssueTopics(context.Background(), db, pub, connected, "homelab", time.Millisecond, log); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("connected called %d times, want 3", calls)
	}
	if len(pub.topics) != 2 || pub.topics[0] != "homelab/problems/3" || pub.topics[1] != "homelab/problems/9" {
		t.Fatalf("topics %v", pub.topics)
	}
	if _, ok := db.meta[oldTopicsKey]; !ok {
		t.Fatal("key not set")
	}
}

type fakeVault struct {
	order    *[]string
	checkErr error
	pollErr  error
	ran      chan struct{}
}

func (f *fakeVault) Check() error        { *f.order = append(*f.order, "check"); return f.checkErr }
func (f *fakeVault) Poll() error         { *f.order = append(*f.order, "poll"); return f.pollErr }
func (f *fakeVault) Run(context.Context) { close(f.ran) }

func TestStartVaultThenOutbox(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	for name, v := range map[string]*fakeVault{
		"ok":          {},
		"poll fails":  {pollErr: errors.New("boom")},
		"unavailable": {checkErr: errors.New("gone")},
	} {
		var order []string
		v.order, v.ran = &order, make(chan struct{})
		startVaultThenOutbox(context.Background(), v, func() { order = append(order, "outbox") }, log)
		want := "check,poll,outbox"
		if v.checkErr != nil {
			want = "check,outbox"
		}
		if got := strings.Join(order, ","); got != want {
			t.Errorf("%s: order %s want %s", name, got, want)
		}
		select {
		case <-v.ran:
		case <-time.After(time.Second):
			t.Errorf("%s: the read-back loop did not start", name)
		}
	}
	var order []string
	startVaultThenOutbox(context.Background(), nil, func() { order = append(order, "outbox") }, log)
	if len(order) != 1 {
		t.Errorf("no vault: %v", order)
	}
}
