package api_test

import (
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/ruletest"
)

// The snapshot fields follow the setting: hooks that are always wired report
// "off" while snapshots are off and show up when the keep count rises.
func TestAboutSnapshotsFollowTheSetting(t *testing.T) {
	var on atomic.Bool
	r := selfRig(t, nil, func(r *rig, s *api.Server) {
		s.LastSnapshot = func() (time.Time, error) { return r.now.Add(-time.Hour), nil }
		s.NextSnapshot = func(now time.Time) time.Time { return now.Add(2 * time.Hour) }
		s.SnapshotsOn = on.Load
	})
	a := decode[aboutBody](t, r.do("GET", "/api/about", ""))
	if a.Snapshots || a.NextSnapshotAt != "" {
		t.Fatalf("snapshots off: %+v", a)
	}
	on.Store(true)
	a = decode[aboutBody](t, r.do("GET", "/api/about", ""))
	if !a.Snapshots || a.NextSnapshotAt == "" {
		t.Fatalf("snapshots on: %+v", a)
	}
}

// Rule tests answer 503 while the history fetcher has no source and work as
// soon as a source is set, with no new Server.
func TestRuleTestFollowsTheHistorySources(t *testing.T) {
	r := ruleTestRig(t)
	fetch := &history.Fetcher{}
	now := func() time.Time { return r.now }
	srv := &api.Server{State: r.st, Now: now, Engine: r.eng, DeleteNode: r.db.DeleteNode, Map: r.m,
		RuleTest: &ruletest.Tester{State: r.st, Fetch: fetch, StaleAfter: 5 * time.Minute, Now: now},
		History:  fetch}
	r.h = srv.Handler()
	var diskID int64
	for _, x := range decode[[]engine.Rule](t, r.do("GET", "/api/rules", "")) {
		if x.Name == "Disk usage" {
			diskID = x.ID
		}
	}
	path := "/api/rules/" + strconv.FormatInt(diskID, 10) + "/test"
	r.want(r.do("POST", path, ""), http.StatusServiceUnavailable)
	r.want(r.do("GET", "/api/history/series?node=orion&key=fs_usage/root", ""), http.StatusServiceUnavailable)
	fetch.SetSources([]history.Source{&history.Own{R: r.db, SampleEvery: 5 * time.Minute}})
	r.want(r.do("POST", path, ""), http.StatusOK)
	fetch.SetSources(nil)
	r.want(r.do("POST", path, ""), http.StatusServiceUnavailable)
}
