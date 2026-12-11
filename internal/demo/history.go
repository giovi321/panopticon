package demo

import (
	"context"
	"math"
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// HistoryStore is what SeedHistory writes to.
type HistoryStore interface {
	AppendHistory([]store.HistoryRow) error
	History(item string, from, to time.Time) ([]store.HistoryPoint, error)
}

type demoSeries struct {
	node, name, key, item string
	value                 func(at time.Time, r *rand.Rand) (float64, bool) // false: not reporting
}

// minuteOfDay and day place a time on the UTC clock, so a series gives the
// same value for the same minute on every run and a restart that fills the
// gap since the last run joins up with what is already stored.
func minuteOfDay(at time.Time) int { return at.UTC().Hour()*60 + at.UTC().Minute() }
func day(at time.Time) int64       { return at.Unix() / 86400 }

// demoSeriesList are invented values for a few hosts, shaped so the default
// rules have something to find in any 7 days: a disk that fills through the
// day and is pruned at 02:00 UTC, memory spikes every few days, and an
// agent that goes silent for three hours once a week.
func demoSeriesList() []demoSeries {
	list := []demoSeries{
		{"nimbus", "nimbus", "fs_usage/root", "Filesystem / usage", func(at time.Time, r *rand.Rand) (float64, bool) {
			h := float64(minuteOfDay(at)) / 60
			growth := math.Mod(h+22, 24) * 0.30
			return 84 + growth + r.Float64()*0.2, true
		}},
		{"pike", "pike", "memory_used", "Memory used", func(at time.Time, r *rand.Rand) (float64, bool) {
			v := 71 + 6*math.Sin(float64(at.Unix()/60)/180) + r.Float64()*1.5
			m, d := minuteOfDay(at), day(at)
			if (d%3 == 1 && m >= 600 && m < 630) || (d%4 == 2 && m >= 1200 && m < 1215) {
				v = 92 + r.Float64()*2
			}
			return v, true
		}},
		{"orion", "orion", "fs_usage/root", "Filesystem / usage", func(at time.Time, r *rand.Rand) (float64, bool) {
			week := float64((at.Unix()/60)%10080) / 10080
			return 33.5 + week*1.5, true
		}},
		{"orion", "orion", "memory_used", "Memory used", func(at time.Time, r *rand.Rand) (float64, bool) {
			// Between the rule's clear (80) and the demo override's raise (95): the
			// open sample issue on this item stays open.
			return 93.5 + 0.8*math.Sin(float64(at.Unix()/60)/97) + r.Float64()*0.4, true
		}},
		{"kestrel", "kestrel", "fs_usage/root", "Filesystem / usage", func(at time.Time, r *rand.Rand) (float64, bool) {
			week := float64((at.Unix()/60)%10080) / 10080
			return 77 + week*0.8, true
		}},
		{"wren", "wren", "fs_usage/root", "Filesystem / usage", func(at time.Time, r *rand.Rand) (float64, bool) {
			if m := minuteOfDay(at); day(at)%7 == 3 && m >= 100 && m < 280 {
				return 0, false
			}
			return 31, true
		}},
	}
	// CPU on every demo host and memory where the list above has none, for
	// the dashboard sparklines, gauges and charts: a working-day rhythm
	// plus a wobble that changes every 5 minutes, below the default rules.
	cpu := []struct {
		id, name  string
		base, amp float64
	}{
		{"orion", "orion", 14, 10}, {"nimbus", "nimbus", 24, 14}, {"pike", "pike", 20, 40},
		{"marlin", "marlin", 12, 22}, {"kestrel", "kestrel", 3, 4}, {"wren", "wren", 18, 8},
	}
	for i, c := range cpu {
		c, seed := c, float64(i*7+3)
		list = append(list, demoSeries{c.id, c.name, "cpu_usage", "CPU usage", func(at time.Time, _ *rand.Rand) (float64, bool) {
			return math.Min(88, c.base+c.amp*dayCurve(at)+wobble(at, seed)*c.amp*0.25), true
		}})
	}
	mem := []struct {
		id, name string
		base     float64
	}{
		{"nimbus", "nimbus", 68}, {"marlin", "marlin", 61}, {"kestrel", "kestrel", 21},
		{"wren", "wren", 38},
	}
	for i, m := range mem {
		m, seed := m, float64(i*5+11)
		list = append(list, demoSeries{m.id, m.name, "memory_used", "Memory used", func(at time.Time, _ *rand.Rand) (float64, bool) {
			return m.base + 2*dayCurve(at) + wobble(at, seed), true
		}})
	}
	return list
}

// dayCurve is 0 at night and 1 in the evening (UTC), in 5 minute steps.
func dayCurve(at time.Time) float64 {
	h := float64(minuteOfDay(at.Truncate(5*time.Minute))) / 60
	return math.Max(0, math.Sin((h-7)/24*2*math.Pi*0.9))
}

// wobble is a value between -1 and 1 that stays the same for 5 minutes, so
// the seeder stores one row per 5 minutes for a quiet series.
func wobble(at time.Time, seed float64) float64 {
	k := float64(at.Unix() / 300)
	return math.Sin(k*0.71+seed) * math.Cos(k*0.23+seed*1.7)
}

// SeedHistory puts the demo hosts and their items into the state and a week
// of their values into the own history, so "test against last 7 days" has
// something to replay in demo mode. A database that already holds the last
// hour of these items is left alone; otherwise each item is written from its
// newest stored point, or from 7 days back, up to now.
func SeedHistory(st *state.State, h HistoryStore, now time.Time) error {
	now = now.UTC().Truncate(time.Minute)
	list := demoSeriesList()
	seenNode := map[string]bool{}
	var nodes []state.Node
	var items []state.Item
	r := rand.New(rand.NewPCG(7, 2026))
	for _, s := range list {
		if !seenNode[s.node] {
			seenNode[s.node] = true
			nodes = append(nodes, state.Node{ID: s.node, Name: s.name, Kind: "host", Source: "server-status",
				Origin: state.OriginReported, Availability: "online", LastSeen: now})
		}
		v, _ := s.value(now, r)
		v = math.Round(v*10) / 10
		items = append(items, state.Item{ID: state.ItemID(s.node, s.key), Node: s.node, Key: s.key, Name: s.item,
			Unit: "%", Kind: state.KindNumber, Source: "server-status", Value: strconv.FormatFloat(v, 'f', -1, 64), Num: &v, Seen: now})
	}
	st.Load(nodes, items)

	if pts, err := h.History(items[0].ID, now.Add(-time.Hour), now); err != nil {
		return err
	} else if len(pts) > 1 {
		return nil
	}
	const sample = 5 * time.Minute
	for _, s := range list {
		id := state.ItemID(s.node, s.key)
		start := now.Add(-7 * 24 * time.Hour)
		stored, err := h.History(id, start, now)
		if err != nil {
			return err
		}
		if n := len(stored); n > 0 && stored[n-1].At.After(start) {
			start = stored[n-1].At.Truncate(time.Minute).Add(time.Minute)
		}
		var rows []store.HistoryRow
		var last *float64
		var lastAt time.Time
		for at := start; !at.After(now); at = at.Add(time.Minute) {
			v, ok := s.value(at, r)
			if !ok {
				continue
			}
			v = math.Round(v*10) / 10
			if last != nil && *last == v && at.Sub(lastAt) < sample {
				continue
			}
			x := v
			rows = append(rows, store.HistoryRow{Item: id, At: at, Num: &x})
			last, lastAt = &x, at
		}
		if err := h.AppendHistory(rows); err != nil {
			return err
		}
	}
	return nil
}

// RunMetrics keeps the history items of orion current: SeedHistory sets
// them once, and an item not seen within the stale time has "no current
// value" in the rule meter and in a rule check. It re-observes them every
// 30 s with the value the series gives now.
func RunMetrics(ctx context.Context, st *state.State, now func() time.Time) {
	var list []demoSeries
	for _, s := range demoSeriesList() {
		if s.node == "orion" {
			list = append(list, s)
		}
	}
	r := rand.New(rand.NewPCG(7, 2026))
	feed := func() {
		t := now().UTC()
		for _, s := range list {
			if v, ok := s.value(t, r); ok {
				v = math.Round(v*10) / 10
				st.Observe(state.Observation{Node: s.node, Key: s.key, Source: "server-status",
					Raw: strconv.FormatFloat(v, 'f', -1, 64), Kind: state.KindNumber, At: t})
			}
		}
	}
	feed()
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			feed()
		}
	}
}
