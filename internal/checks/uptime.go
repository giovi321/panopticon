package checks

import "github.com/giovi321/panopticon/internal/store"

// Uptime is the share of successful results. Results taken while a
// maintenance window or a node hold covered the node are left out.
type Uptime struct {
	Ratio   *float64 `json:"ratio"`   // nil: no data
	Counted int      `json:"counted"` // results counted (quiet ones excluded)
}

// UptimeOf adds up rollups and raw results, which must not cover the same
// results twice.
func UptimeOf(rollups []store.CheckRollup, raw []store.CheckResult) Uptime {
	var ok, counted int
	for _, r := range rollups {
		ok += r.OK
		counted += r.Total - r.Maint
	}
	for _, r := range raw {
		if r.Quiet {
			continue
		}
		counted++
		if r.OK {
			ok++
		}
	}
	u := Uptime{Counted: counted}
	if counted > 0 {
		ratio := float64(ok) / float64(counted)
		u.Ratio = &ratio
	}
	return u
}
