package main

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/disklayout"
	"github.com/giovi321/panopticon/internal/disks"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/smartreview"
	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// smartCounters are the disk items whose history a review reads.
var smartCounters = []string{
	disks.LeafPowerOnHours, disks.LeafReallocated, disks.LeafPending, disks.LeafOfflineUncor, disks.LeafCRCErrors,
	disks.LeafPercentUsed, disks.LeafAvailSpare, disks.LeafMediaErrors, disks.LeafTemperature,
}

// smartInputs gathers what a review needs besides the stored tests and
// reviews: the drive and its score from the disk rows, its counters from the
// history store and its arrays from the disk layout. It reads no
// secrets, users, sessions or target settings.
type smartInputs struct {
	st      *state.State
	db      *store.Store
	layout  *disklayout.Tracker
	now     func() time.Time
	log     *slog.Logger
	history func(item string, from, to time.Time) ([]store.HistoryPoint, error)
}

func capacityText(b *float64) string {
	if b == nil || *b <= 0 {
		return ""
	}
	if *b >= 1e12 {
		return fmt.Sprintf("%.1f TB", *b/1e12)
	}
	return fmt.Sprintf("%.0f GB", *b/1e9)
}

func (g *smartInputs) rows(node string) []disks.Row {
	rows := disks.Collect(g.st, node)
	if g.layout != nil {
		chains := g.layout.ChainsAll()
		for i := range rows {
			rows[i].Chains = chains(rows[i].Host, rows[i].ID)
		}
	}
	return rows
}

// Locate finds the host of a disk component.
func (g *smartInputs) Locate(component string) (string, bool) {
	for _, r := range disks.Collect(g.st, "") {
		if r.ID == component {
			return r.Host, true
		}
	}
	return "", false
}

// Gather reads the live inputs of one drive.
func (g *smartInputs) Gather(node, component string) smartreview.Inputs {
	var in smartreview.Inputs
	rows := g.rows(node)
	var me *disks.Row
	for i := range rows {
		if rows[i].ID == component {
			me = &rows[i]
		}
	}
	if me == nil {
		return in
	}
	in.Drive = smartreview.Drive{Host: node, Component: component, Name: me.Name, Model: me.Model, Serial: me.Serial,
		Capacity: capacityText(me.CapacityBytes), Rotation: me.Rotation}
	if me.PowerOnHours != nil {
		in.Drive.PowerOnHours = int64(*me.PowerOnHours)
	}
	score := me.Score
	in.Score, in.ScoreReasons = &score, me.Reasons

	now := g.now()
	from := now.AddDate(0, -smartreview.HistoryMonths, 0)
	for _, leaf := range smartCounters {
		pts, err := g.history(state.ItemID(node, component+"/"+leaf), from, now)
		if err != nil {
			g.log.Warn("smart review history unreadable", "component", component, "item", leaf, "err", err)
			continue
		}
		s := smartreview.Series{Item: leaf}
		for _, p := range pts {
			if p.Num != nil {
				s.Points = append(s.Points, smartreview.HistoryPoint{At: p.At, V: *p.Num})
			}
		}
		if len(s.Points) > 0 {
			in.Series = append(in.Series, s)
		}
	}

	counters := sectorCounters(g.st.Items(node))
	for _, ch := range me.Chains {
		if ch.Array == "" {
			continue
		}
		grp := smartreview.Group{Name: ch.Array, Level: ch.Level, State: ch.StateLevel}
		for _, o := range rows {
			for _, oc := range o.Chains {
				if oc.Array != ch.Array || oc.Component != ch.Component {
					continue
				}
				sc := o.Score
				m := smartreview.Member{Component: o.ID, Device: o.Name, Serial: o.Serial, Score: &sc}
				c := counters[o.ID]
				m.Pending, m.Reallocated, m.OfflineUncor = c[disks.LeafPending], c[disks.LeafReallocated], c[disks.LeafOfflineUncor]
				grp.Members = append(grp.Members, m)
				break
			}
		}
		in.Groups = append(in.Groups, grp)
	}
	return in
}

// sectorCounters reads the current pending, reallocated and offline
// uncorrectable sector counts of each disk component in a node's items, so a
// review sees each array partner's own condition.
func sectorCounters(items []state.Item) map[string]map[string]*float64 {
	out := map[string]map[string]*float64{}
	for _, it := range items {
		comp, leaf, ok := strings.Cut(it.Key, "/")
		if !ok || it.Num == nil || !strings.HasPrefix(comp, disks.ComponentPrefix) {
			continue
		}
		if leaf != disks.LeafPending && leaf != disks.LeafReallocated && leaf != disks.LeafOfflineUncor {
			continue
		}
		if out[comp] == nil {
			out[comp] = map[string]*float64{}
		}
		v := *it.Num
		out[comp][leaf] = &v
	}
	return out
}

// startSmartReview runs the SMART review service beside triage, with the
// router the triage tasks use, and hooks it to the disk health score.
func startSmartReview(ctx context.Context, live *settings.Live, db *store.Store, router *ai.Router, st *state.State,
	layout *disklayout.Tracker, eng *engine.Engine, scores *disks.Service, now func() time.Time, log *slog.Logger) *smartreview.Service {
	g := &smartInputs{st: st, db: db, layout: layout, now: now, log: log, history: db.History}
	items := &smartreview.Items{State: st, Store: db, Now: now, Log: log}
	if layout != nil {
		items.Groups = func(node string) ([]smartreview.RedundancyGroup, bool) {
			l, ok := layout.Layout(node)
			if !ok || !l.Latest.Complete {
				return nil, false
			}
			return smartreview.GroupsFromPayload(l.Payload), true
		}
	}
	if eng != nil {
		items.Rules = func() []engine.Rule { rs, _ := eng.Rules(); return rs }
	}
	svc := &smartreview.Service{
		Store: db, Router: router, Gather: g.Gather, Locate: g.Locate, Now: now, Log: log,
		OnFinished: items.WriteVerdict,
		Model: func() string {
			m := live.Get().Config.AI.Tasks.SmartReview.Model
			if m == nil {
				return "sonnet"
			}
			return *m
		},
	}
	if scores != nil {
		scores.SetOnScore(func(node, component string, score float64, _ time.Time) {
			svc.OnScore(node, component, score, now())
		})
	}
	go items.Run(ctx)
	go func() {
		svc.Run(ctx)
		if scores != nil {
			scores.SetOnScore(nil)
		}
	}()
	return svc
}
