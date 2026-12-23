package smartreview

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/giovi321/panopticon/internal/store"
)

// Decision is the verdict computed from the drive's counters by fixed rules.
// The review's model explains it; it does not choose it.
type Decision struct {
	Base      string
	Verdict   string
	ArrayRisk string
	// Why lists the rules that set the base verdict and the array risk, one
	// line each; empty for a healthy drive in a healthy array.
	Why []string
}

// Failure-predicting ATA attributes: a value above 0, or a past threshold
// crossing on one of them, is a measurable sign.
const (
	attrReallocated   = 5
	attrReportedUncor = 187
	attrPending       = 197
	attrOfflineUncor  = 198
)

var predictive = map[int]string{
	attrReallocated:   "Reallocated_Sector_Ct",
	attrReportedUncor: "Reported_Uncorrect",
	attrPending:       "Current_Pending_Sector",
	attrOfflineUncor:  "Offline_Uncorrectable",
}

// report is the part of a smartctl JSON report the rules read.
type report struct {
	Status *struct {
		Passed *bool `json:"passed"`
	} `json:"smart_status"`
	ATA *struct {
		Table []struct {
			ID         int    `json:"id"`
			Name       string `json:"name"`
			Value      *int   `json:"value"`
			Thresh     *int   `json:"thresh"`
			WhenFailed string `json:"when_failed"`
			Raw        struct {
				Value *float64 `json:"value"`
			} `json:"raw"`
		} `json:"table"`
	} `json:"ata_smart_attributes"`
	NVMe *struct {
		CriticalWarning *int     `json:"critical_warning"`
		MediaErrors     *float64 `json:"media_errors"`
		AvailableSpare  *int     `json:"available_spare"`
		SpareThreshold  *int     `json:"available_spare_threshold"`
		PercentageUsed  *int     `json:"percentage_used"`
	} `json:"nvme_smart_health_information_log"`
}

// parseReport reads a stored payload: the agent's wrapper with a smartctl
// key, or a bare smartctl report. ok is false when nothing readable is there.
func parseReport(payload []byte) (report, bool) {
	if len(payload) == 0 {
		return report{}, false
	}
	raw := payload
	var top map[string]json.RawMessage
	if json.Unmarshal(payload, &top) == nil {
		if sm, ok := top["smartctl"]; ok {
			raw = sm
		}
	}
	var r report
	if json.Unmarshal(raw, &r) != nil {
		return report{}, false
	}
	if r.Status == nil && r.ATA == nil && r.NVMe == nil {
		return report{}, false
	}
	return r, true
}

// raw returns the raw value of an ATA attribute; ok is false when the report
// does not carry it.
func (r report) raw(id int) (float64, bool) {
	if r.ATA == nil {
		return 0, false
	}
	for _, a := range r.ATA.Table {
		if a.ID == id && a.Raw.Value != nil {
			return *a.Raw.Value, true
		}
	}
	return 0, false
}

func (r report) mediaErrors() (float64, bool) {
	if r.NVMe == nil || r.NVMe.MediaErrors == nil {
		return 0, false
	}
	return *r.NVMe.MediaErrors, true
}

// counterFn reads one failure counter out of a report.
type counterFn struct {
	name string
	get  func(report) (float64, bool)
}

func ataCounter(id int) counterFn {
	return counterFn{name: predictive[id], get: func(r report) (float64, bool) { return r.raw(id) }}
}

var growthCounters = []counterFn{
	ataCounter(attrReallocated),
	ataCounter(attrReportedUncor),
	{name: "NVMe media_errors", get: report.mediaErrors},
}

type level int

const (
	healthy level = iota
	watch
	replaceSoon
	replaceNow
)

// decider collects the signs; the worst one sets the base verdict.
type decider struct {
	worst level
	why   []string
}

func (d *decider) sign(l level, format string, args ...any) {
	if l > d.worst {
		d.worst = l
	}
	if l > healthy {
		d.why = append(d.why, verdictValues[l]+": "+fmt.Sprintf(format, args...))
	}
}

// reports returns the drive's readable reports, newest first: the current
// one (the triggering test's, or the newest stored when no test triggered the
// review) and then the older ones.
func reports(in BundleInput) []report {
	tests := append([]store.SmartTest{}, in.Tests...)
	sort.SliceStable(tests, func(i, j int) bool { return tests[i].EndedAt.After(tests[j].EndedAt) })
	var out []report
	seen := map[int64]bool{}
	cur := in.Report
	if in.Test != nil {
		if len(cur) == 0 {
			cur = in.Test.Payload
		}
		seen[in.Test.ID] = true
	} else if len(cur) > 0 && len(tests) > 0 {
		seen[tests[0].ID] = true
	}
	if r, ok := parseReport(cur); ok {
		out = append(out, r)
	}
	for _, t := range tests {
		if seen[t.ID] {
			continue
		}
		seen[t.ID] = true
		if in.Test != nil && t.EndedAt.After(in.Test.EndedAt) {
			continue // newer than the test under review
		}
		if r, ok := parseReport(t.Payload); ok {
			out = append(out, r)
		}
	}
	return out
}

// latestResult is the result of the newest test that finished with a verdict
// of its own (passed or failed). Timeouts and aborts say nothing about the
// media and are skipped.
func latestResult(in BundleInput) string {
	tests := append([]store.SmartTest{}, in.Tests...)
	if in.Test != nil {
		tests = append(tests, *in.Test)
	}
	sort.SliceStable(tests, func(i, j int) bool { return tests[i].EndedAt.After(tests[j].EndedAt) })
	for _, t := range tests {
		if in.Test != nil && t.EndedAt.After(in.Test.EndedAt) {
			continue
		}
		if t.Result == "passed" || t.Result == "failed" {
			return t.Result
		}
	}
	return ""
}

// Decide computes the verdict from the drive's own counters and its array.
//
// replace_now: SMART overall status failed, the newest decided self-test
// failed, pending or offline uncorrectable sectors above 0, an NVMe critical
// warning, or a failure counter that rose in each of the last two report
// intervals. replace_soon: a failure counter (reallocated, reported
// uncorrectable, NVMe media errors) that rose since the previous report, NVMe
// spare below its threshold, or NVMe wear at 100% or more. watch: a failure
// counter above 0 but stable, an attribute at or below its threshold now, or
// a past threshold crossing on a failure-predicting attribute. Everything
// else is healthy: age, load cycles, temperature history, vendor-encoded
// error rates, CRC errors, timed-out or aborted tests. A drive with no
// readable report is watch, since it cannot be judged.
//
// The array raises the verdict one step when it is degraded or rebuilding,
// or when a partner shows a degradation sign of its own (see partnerSigns).
// A partner with stable reallocated sectors or a base verdict of watch only
// reduces the array: its own verdict carries it, the drive next to it is not
// raised.
func Decide(in BundleInput) Decision {
	d := &decider{}
	reps := reports(in)
	if len(reps) == 0 {
		d.sign(watch, "no readable SMART report is stored, so the drive cannot be judged")
	}
	if latestResult(in) == "failed" {
		d.sign(replaceNow, "the newest decided self-test failed")
	}
	if len(reps) > 0 {
		cur := reps[0]
		if cur.Status != nil && cur.Status.Passed != nil && !*cur.Status.Passed {
			d.sign(replaceNow, "smart_status.passed is false")
		}
		for _, id := range []int{attrPending, attrOfflineUncor} {
			if v, ok := cur.raw(id); ok && v > 0 {
				d.sign(replaceNow, "%s is %g", predictive[id], v)
			}
		}
		if n := cur.NVMe; n != nil {
			if n.CriticalWarning != nil && *n.CriticalWarning != 0 {
				d.sign(replaceNow, "NVMe critical_warning is %d", *n.CriticalWarning)
			}
			if n.AvailableSpare != nil && n.SpareThreshold != nil && *n.AvailableSpare < *n.SpareThreshold {
				d.sign(replaceSoon, "NVMe available_spare %d%% is below its threshold %d%%", *n.AvailableSpare, *n.SpareThreshold)
			}
			if n.PercentageUsed != nil && *n.PercentageUsed >= 100 {
				d.sign(replaceSoon, "NVMe percentage_used is %d%%", *n.PercentageUsed)
			}
		}
		for _, c := range growthCounters {
			v, ok := c.get(cur)
			if !ok {
				continue
			}
			var prev, prev2 *float64
			if len(reps) > 1 {
				if p, ok := c.get(reps[1]); ok {
					prev = &p
				}
			}
			if len(reps) > 2 {
				if p, ok := c.get(reps[2]); ok {
					prev2 = &p
				}
			}
			switch {
			case prev != nil && prev2 != nil && v > *prev && *prev > *prev2:
				d.sign(replaceNow, "%s rose in each of the last two intervals: %g, %g, %g", c.name, *prev2, *prev, v)
			case prev != nil && v > *prev:
				d.sign(replaceSoon, "%s rose from %g to %g since the previous report", c.name, *prev, v)
			case v > 0:
				d.sign(watch, "%s is %g, stable", c.name, v)
			}
		}
		if cur.ATA != nil {
			for _, a := range cur.ATA.Table {
				if a.Value != nil && a.Thresh != nil && *a.Thresh > 0 && *a.Value <= *a.Thresh {
					d.sign(watch, "%s value %d is at or below its threshold %d now", a.Name, *a.Value, *a.Thresh)
				} else if _, ok := predictive[a.ID]; ok && a.WhenFailed != "" && a.WhenFailed != "-" {
					d.sign(watch, "%s crossed its threshold in the past (when_failed %s)", a.Name, a.WhenFailed)
				}
			}
		}
	}

	risk := "none"
	var riskWhy []string
	for _, g := range in.Groups {
		st, sync := strings.ToLower(g.State), strings.ToLower(g.SyncAction)
		if strings.Contains(st, "degraded") || strings.Contains(st, "fail") || sync == "recover" {
			risk = "at_risk"
			riskWhy = append(riskWhy, fmt.Sprintf("array %s is %s (sync action %s)", g.Name, orNone(g.State), orNone(g.SyncAction)))
		}
		for _, m := range g.Members {
			if (m.Serial != "" && m.Serial == in.Drive.Serial) || (m.Component != "" && m.Component == in.Drive.Component) {
				continue
			}
			if signs, _ := partnerSigns(m); len(signs) > 0 {
				risk = "at_risk"
				riskWhy = append(riskWhy, fmt.Sprintf("partner %s in %s: %s", orNone(m.Serial), g.Name, strings.Join(signs, "; ")))
			} else if (m.BaseVerdict == "watch" || (m.Reallocated != nil && *m.Reallocated > 0)) && risk == "none" {
				risk = "reduced"
			}
		}
	}
	final := d.worst
	if risk == "at_risk" && final < replaceNow {
		final++
	}
	why := d.why
	for _, w := range riskWhy {
		why = append(why, "array at risk: "+w)
	}
	return Decision{Base: verdictValues[d.worst], Verdict: verdictValues[final], ArrayRisk: risk, Why: why}
}

// decisionLead introduces the computed verdict in the bundle.
const decisionLead = "Computed from the counters above by fixed rules. Reply with these three values unchanged and explain them.\n\n"

// decisionSection states the computed verdict for the model to explain.
func decisionSection(d Decision) string {
	var b strings.Builder
	fmt.Fprintf(&b, "- base_verdict: %s\n- verdict: %s\n- array_risk: %s\n", d.Base, d.Verdict, d.ArrayRisk)
	if len(d.Why) == 0 {
		b.WriteString("- rules that fired: none\n")
	}
	for _, w := range d.Why {
		b.WriteString("- rule: " + w + "\n")
	}
	return b.String()
}
