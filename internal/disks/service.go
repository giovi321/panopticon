package disks

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

// Service keeps the derived score item of every disk current: one item
// <component>/disk_health_score on the host node, recomputed whenever an
// item of the disk changes, with the reasons as the item's attributes
// ({"reasons": [{"label", "points"}]}). The item carries the time of the
// disk's newest input, so a host that stops reporting leaves the score
// stale as well, and the "Disk health low" rule treats it like any other
// stale item.
type Service struct {
	State *state.State

	onScore atomic.Pointer[ScoreFunc]
}

// ScoreFunc is told the new score of a disk: the host node, the component,
// the score and the time of its newest input.
type ScoreFunc func(node, component string, score float64, at time.Time)

// SetOnScore sets the function called each time a disk's score item is
// written with a new value, including its first. It may be called while the
// service runs; nil stops the calls.
func (s *Service) SetOnScore(f ScoreFunc) {
	if f == nil {
		s.onScore.Store(nil)
		return
	}
	s.onScore.Store(&f)
}

// attrs is what the score item's attributes hold.
type attrs struct {
	Reasons []Reason `json:"reasons"`
}

// Update writes the score of every disk whose score, reasons or inputs
// changed since the last call. It writes nothing for a disk with no timed
// value yet (only retained values), and nothing when nothing changed, so
// the notification of its own writes does not start another round.
func (s *Service) Update() {
	existing := map[string]state.Item{}
	for _, it := range s.State.Items("") {
		if c, leaf, ok := split(it.Key); ok && leaf == LeafScore {
			existing[it.Node+"\x00"+c] = it
		}
	}
	// A score item written before a component was recognised as virtual (or
	// as having no SMART data) is removed, not left to go stale.
	for k, leaves := range groupDisks(s.State, "") {
		node, comp, _ := strings.Cut(k, "\x00")
		if n, ok := s.State.Node(node); ok && IsPhysical(comp, leaves) && !virtualLeaves(n, comp, leaves) {
			continue
		}
		if _, have := existing[k]; have {
			s.State.ForgetItem(node, ScoreKey(comp))
		}
	}
	for _, r := range Collect(s.State, "") {
		if r.Seen.IsZero() {
			continue
		}
		key := ScoreKey(r.ID)
		cur, have := existing[r.Host+"\x00"+r.ID]
		name := RowLabel(r) + " health score"
		want := strconv.Itoa(r.Score)
		wantAttrs, _ := json.Marshal(attrs{Reasons: r.Reasons})
		if !have || cur.Name != name || cur.Kind != state.KindNumber {
			s.State.SetItemMeta(r.Host, key, Source, state.Meta{Name: name, Kind: state.KindNumber})
		}
		if !have || cur.Value != want || r.Seen.After(cur.Seen) {
			s.State.Observe(state.Observation{Node: r.Host, Key: key, Source: Source, Raw: want, Kind: state.KindNumber, At: r.Seen})
			if f := s.onScore.Load(); f != nil {
				(*f)(r.Host, r.ID, float64(r.Score), r.Seen)
			}
		}
		if !have || !bytes.Equal(cur.Attributes, wantAttrs) {
			s.State.SetItemAttributes(r.Host, key, Source, wantAttrs)
		}
	}
}

// Run updates after the state changes (at most once in two seconds, so a
// burst of disk items makes one round) and every minute until ctx ends.
func (s *Service) Run(ctx context.Context) {
	ch, cancel := s.State.Subscribe()
	defer cancel()
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	s.Update()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-ch:
			select {
			case <-time.After(2 * time.Second):
			case <-ctx.Done():
				return
			}
		}
		s.Update()
	}
}
