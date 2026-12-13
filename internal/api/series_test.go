package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
	"github.com/giovi321/panopticon/internal/history"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
	"golang.org/x/crypto/bcrypt"
)

// fakeHA is a Home Assistant source that covers orion/temperature only,
// with a change every hour.
type fakeHA struct{ asked int }

func (f *fakeHA) Name() string { return history.SourceHA }

func (f *fakeHA) Fetch(_ context.Context, items []history.ItemRef, from, to time.Time) (map[string]history.Series, map[string]string, error) {
	f.asked++
	out, why := map[string]history.Series{}, map[string]string{}
	for _, it := range items {
		if it.Key != "temperature/cpu" {
			why[it.ID] = "has no entity for this item"
			continue
		}
		var pts []history.Point
		for at := from.Truncate(time.Hour); !at.After(to); at = at.Add(time.Hour) {
			v := 50.0
			pts = append(pts, history.Point{At: at, Num: &v})
		}
		out[it.ID] = history.Series{Ref: "sensor.orion_cpu_temp", Points: pts}
	}
	return out, why, nil
}

type seriesBody struct {
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	Step      int64     `json:"stepSeconds"`
	Requested string    `json:"requested"`
	Order     []string  `json:"order"`
	Notes     []string  `json:"notes"`
	Series    []struct {
		Item, Node, Key, Name, Unit, Source, Ref, Note string
		Points                                         []struct {
			T           time.Time
			V, Min, Max *float64
		}
	} `json:"series"`
}

func seriesRig(t *testing.T, ha *fakeHA) *rig {
	r := newRig(t, nil)
	now := func() time.Time { return r.now }
	srcs := []history.Source{}
	if ha != nil {
		srcs = append(srcs, ha)
	}
	srcs = append(srcs, &history.Own{R: r.db, SampleEvery: 5 * time.Minute})
	srv := &api.Server{State: r.st, Now: now, Engine: r.eng, Map: r.m, History: &history.Fetcher{Sources: srcs}}
	r.h = srv.Handler()
	r.st.Observe(state.Observation{Node: "orion", Key: "cpu_usage", Source: "server-status", Raw: "20", At: r.now})
	r.st.SetItemMeta("orion", "cpu_usage", "server-status", state.Meta{Name: "CPU usage", Unit: "%", Kind: state.KindNumber})
	// A day of CPU every minute, 10 % before noon yesterday and 30 % after.
	var rows []store.HistoryRow
	for at := r.now.Add(-24 * time.Hour); !at.After(r.now); at = at.Add(time.Minute) {
		v := 10.0
		if !at.Before(r.now.Add(-12 * time.Hour)) {
			v = 30
		}
		rows = append(rows, store.HistoryRow{Item: "orion/cpu_usage", At: at, Num: &v})
	}
	if err := r.db.AppendHistory(rows); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSeriesDownsamplesOwnHistory(t *testing.T) {
	r := seriesRig(t, nil)
	w := r.do("GET", "/api/history/series?node=orion&key=cpu_usage&range=24h&points=48", "")
	r.want(w, http.StatusOK)
	b := decode[seriesBody](t, w)
	if !b.To.Equal(r.now) || !b.From.Equal(r.now.Add(-24*time.Hour)) || b.Step != 1800 || b.Requested != "auto" {
		t.Fatalf("span %s..%s step %d requested %q", b.From, b.To, b.Step, b.Requested)
	}
	if len(b.Series) != 1 {
		t.Fatalf("series %+v", b.Series)
	}
	s := b.Series[0]
	if s.Source != "own" || s.Name != "CPU usage" || s.Unit != "%" || s.Item != "orion/cpu_usage" || len(s.Points) != 48 {
		t.Fatalf("series %s %s %s %s, %d points", s.Source, s.Name, s.Unit, s.Item, len(s.Points))
	}
	if *s.Points[0].V != 10 || *s.Points[47].V != 30 || *s.Points[47].Min != 30 {
		t.Fatalf("first %v last %v", *s.Points[0].V, *s.Points[47].V)
	}
	// The clock moves on: an hour later the window follows and the last
	// hour, with no rows, is a gap once the 5 minute hold has passed.
	r.now = r.now.Add(time.Hour)
	b = decode[seriesBody](t, r.do("GET", "/api/history/series?node=orion&key=cpu_usage&range=1h&points=12", ""))
	pts := b.Series[0].Points
	if pts[0].V == nil || *pts[0].V != 30 {
		t.Fatalf("the first 5 minutes hold the last value: %+v", pts[0])
	}
	for _, p := range pts[1:] {
		if p.V != nil {
			t.Fatalf("after the hold the series is a gap, got %v at %s", *p.V, p.T)
		}
	}
}

func TestSeriesPointCapAndDefaults(t *testing.T) {
	r := seriesRig(t, nil)
	b := decode[seriesBody](t, r.do("GET", "/api/history/series?node=orion&key=cpu_usage", ""))
	if len(b.Series[0].Points) != 240 || !b.From.Equal(r.now.Add(-24*time.Hour)) {
		t.Fatalf("default: %d points from %s", len(b.Series[0].Points), b.From)
	}
	from := r.now.Add(-2 * time.Hour).Format(time.RFC3339)
	to := r.now.Add(-time.Hour).Format(time.RFC3339)
	b = decode[seriesBody](t, r.do("GET", "/api/history/series?node=orion&key=cpu_usage&from="+from+"&to="+to+"&points=500", ""))
	if len(b.Series[0].Points) != 500 || b.Series[0].Points[0].T.Format(time.RFC3339) != from {
		t.Fatalf("from/to: %d points", len(b.Series[0].Points))
	}
	for _, q := range []string{
		"", "?node=orion", "?key=cpu_usage", "?node=a&key=b&points=1", "?node=a&key=b&points=501",
		"?node=a&key=b&range=15d", "?node=a&key=b&range=soon", "?node=a&key=b&from=yesterday",
		"?node=a&key=b&from=" + to + "&to=" + from, "?node=a&key=b&source=prometheus", "?node=a&key=b&source=openobserve",
	} {
		if w := r.do("GET", "/api/history/series"+q, ""); w.Code != http.StatusBadRequest {
			t.Errorf("%q: %d, want 400", q, w.Code)
		}
	}
	many := "?key=a&key=b&key=c&key=d"
	for _, n := range []string{"n1", "n2", "n3", "n4", "n5", "n6", "n7", "n8", "n9"} {
		many += "&node=" + n
	}
	if w := r.do("GET", "/api/history/series"+many, ""); w.Code != http.StatusBadRequest {
		t.Errorf("36 items: %d, want 400", w.Code)
	}
}

func TestSeriesSourceSelection(t *testing.T) {
	ha := &fakeHA{}
	r := seriesRig(t, ha)
	q := "/api/history/series?node=orion&key=cpu_usage&key=temperature/cpu&range=6h&points=6"
	b := decode[seriesBody](t, r.do("GET", q, ""))
	if len(b.Order) != 2 || b.Order[0] != "home_assistant" || b.Order[1] != "own" {
		t.Fatalf("order %v", b.Order)
	}
	cpu, temp := b.Series[0], b.Series[1]
	if cpu.Source != "own" || cpu.Note != "Home Assistant has no entity for this item" {
		t.Fatalf("cpu came from %s, note %q", cpu.Source, cpu.Note)
	}
	if temp.Source != "home_assistant" || temp.Ref != "sensor.orion_cpu_temp" || len(temp.Points) != 6 || *temp.Points[5].V != 50 {
		t.Fatalf("temp %+v", temp)
	}
	// Forcing own history: the temperature has nothing there.
	b = decode[seriesBody](t, r.do("GET", q+"&source=own", ""))
	if b.Requested != "own" || b.Series[0].Source != "own" || b.Series[1].Source != "none" || len(b.Series[1].Points) != 0 || b.Series[1].Note == "" {
		t.Fatalf("own only: %+v", b.Series)
	}
	// Forcing Home Assistant: the CPU is not covered.
	b = decode[seriesBody](t, r.do("GET", q+"&source=home_assistant", ""))
	if b.Series[0].Source != "none" || b.Series[1].Source != "home_assistant" {
		t.Fatalf("home assistant only: %s %s", b.Series[0].Source, b.Series[1].Source)
	}
}

func TestSeriesEmptyAndOff(t *testing.T) {
	r := seriesRig(t, nil)
	b := decode[seriesBody](t, r.do("GET", "/api/history/series?node=ghost&key=cpu_usage&range=1h", ""))
	s := b.Series[0]
	if s.Source != "none" || len(s.Points) != 0 || s.Note == "" || s.Name != "" {
		t.Fatalf("unknown item %+v", s)
	}
	off := newRig(t, nil)
	off.want(off.do("GET", "/api/history/series?node=orion&key=cpu_usage", ""), http.StatusServiceUnavailable)
	none := &api.Server{State: off.st, History: &history.Fetcher{}}
	off.h = none.Handler()
	off.want(off.do("GET", "/api/history/series?node=orion&key=cpu_usage", ""), http.StatusServiceUnavailable)
}

func TestSeriesSitsBehindAuth(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse battery"), bcrypt.MinCost)
	a, err := auth.New(t.Context(), config.Auth{Basic: config.Basic{Users: []config.BasicUser{{Name: "alex", PasswordHash: string(hash)}}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := seriesRig(t, nil)
	srv := &api.Server{State: r.st, Now: func() time.Time { return r.now }, Auth: a,
		History: &history.Fetcher{Sources: []history.Source{&history.Own{R: r.db, SampleEvery: 5 * time.Minute}}}}
	r.h = srv.Handler()
	r.want(r.do("GET", "/api/history/series?node=orion&key=cpu_usage", ""), http.StatusUnauthorized)
}
