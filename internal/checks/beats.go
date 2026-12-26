package checks

import (
	"slices"
	"time"

	"github.com/giovi321/panopticon/internal/store"
)

// Beat is one bar of a beat strip.
type Beat struct {
	T         time.Time `json:"t"`
	S         string    `json:"s"` // "up", "down", "unknown", "paused", "maint"
	LatencyMS *float64  `json:"latencyMs,omitempty"`
	Err       string    `json:"err,omitempty"`
}

func beatOf(r store.CheckResult) Beat {
	s := "up"
	switch {
	case r.Quiet:
		s = "maint"
	case !r.OK:
		s = "down"
	}
	return Beat{T: r.At, S: s, LatencyMS: &r.LatencyMS, Err: r.Err}
}

// BeatsOf turns results (oldest first) and the state changes of the same check
// (in any order) into the newest n beats, oldest first. Each pause is one
// "paused" beat; a silence of more than twice the interval that no pause
// explains is one "unknown" beat.
func BeatsOf(results []store.CheckResult, changes []store.CheckChange, interval time.Duration, n int) []Beat {
	sorted := slices.Clone(changes)
	slices.SortStableFunc(sorted, func(a, b store.CheckChange) int { return a.At.Compare(b.At) })
	var pauses []time.Time // the start of each pause
	paused := false
	for _, c := range sorted {
		switch c.State {
		case "paused":
			if !paused {
				pauses = append(pauses, c.At)
			}
			paused = true
		case "resumed":
			paused = false
		}
	}
	out := []Beat{}
	next := 0 // the first pause not yet in out
	for i, r := range results {
		sincePrev := false
		for next < len(pauses) && pauses[next].Before(r.At) {
			sincePrev = i > 0 && !pauses[next].Before(results[i-1].At)
			out = append(out, Beat{T: pauses[next], S: "paused"})
			next++
		}
		if i > 0 && !sincePrev && interval > 0 && r.At.Sub(results[i-1].At) > 2*interval {
			out = append(out, Beat{T: results[i-1].At.Add(interval), S: "unknown"})
		}
		out = append(out, beatOf(r))
	}
	for _, t := range pauses[next:] {
		out = append(out, Beat{T: t, S: "paused"})
	}
	if n > 0 && len(out) > n {
		out = out[len(out)-n:]
	}
	return out
}
