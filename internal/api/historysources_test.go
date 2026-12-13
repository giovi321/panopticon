package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/history"
)

// instSrc is a source named by an integration instance id, with a label.
type instSrc struct{ fakeHA }

func (instSrc) Name() string  { return "ha-main" }
func (instSrc) Label() string { return "Home Assistant (ha-main)" }

func (s *instSrc) Fetch(ctx context.Context, items []history.ItemRef, from, to time.Time) (map[string]history.Series, map[string]string, error) {
	return s.fakeHA.Fetch(ctx, items, from, to)
}

func TestHistorySourcesOverview(t *testing.T) {
	r := newRig(t, nil)
	fetch := &history.Fetcher{Sources: []history.Source{&instSrc{}, &history.Own{R: r.db, SampleEvery: 5 * time.Minute}}}
	srv := &api.Server{State: r.st, Now: func() time.Time { return r.now }, History: fetch,
		HistoryOverview: func() history.Overview {
			return history.Overview{Labels: map[string]string{"o2": "OpenObserve (o2)"}, Configured: []string{"ha-main", "o2", "own"},
				Missing:    []history.Missing{{ID: "o2", Why: "is switched off"}},
				Candidates: []history.Candidate{{ID: "ha-main", Name: "Home Assistant", Type: "home_assistant", TypeName: "Home Assistant", Enabled: true}},
				LegacyKeys: []history.LegacyKey{{Key: "history.home_assistant.url", Source: "file"}}}
		}}
	r.h = srv.Handler()
	b := decode[struct {
		Enabled    bool
		Order      []string
		Labels     map[string]string
		Configured []string
		Missing    []history.Missing
		Candidates []history.Candidate
		LegacyKeys []history.LegacyKey
		Notice     *string
	}](t, r.do("GET", "/api/history/sources", ""))
	if !b.Enabled || strings.Join(b.Order, ",") != "ha-main,own" || strings.Join(b.Configured, ",") != "ha-main,o2,own" {
		t.Fatalf("order %+v", b)
	}
	if b.Labels["ha-main"] != "Home Assistant (ha-main)" || b.Labels["own"] != "own history" || b.Labels["o2"] != "OpenObserve (o2)" {
		t.Errorf("labels %v", b.Labels)
	}
	if len(b.Missing) != 1 || b.Missing[0].Why != "is switched off" || len(b.Candidates) != 1 || b.Candidates[0].TypeName != "Home Assistant" ||
		len(b.LegacyKeys) != 1 || b.Notice == nil {
		t.Errorf("overview %+v", b)
	}

	// The series endpoint takes an instance id as source and labels it.
	s := decode[struct {
		Labels map[string]string
		Series []struct{ Source, Note string }
	}](t, r.do("GET", "/api/history/series?node=orion&key=temperature/cpu&range=2h&source=ha-main", ""))
	if s.Series[0].Source != "ha-main" || s.Labels["ha-main"] != "Home Assistant (ha-main)" {
		t.Errorf("series %+v", s)
	}
	r.want(r.do("GET", "/api/history/series?node=orion&key=x&source=o2", ""), http.StatusBadRequest)
	r.want(r.do("GET", "/api/history/series?node=orion&key=x&source=Not%20Valid", ""), http.StatusBadRequest)

	// Without an overview the fields are there, empty.
	bare := &api.Server{State: r.st, History: fetch}
	r.h = bare.Handler()
	raw := r.do("GET", "/api/history/sources", "")
	for _, f := range []string{`"configured":[]`, `"missing":[]`, `"candidates":[]`, `"legacyKeys":[]`, `"notice":""`} {
		if !strings.Contains(raw.Body.String(), f) {
			t.Errorf("answer %s lacks %s", raw.Body.String(), f)
		}
	}
}
