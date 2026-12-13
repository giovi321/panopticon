package smartreview

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/giovi321/panopticon/internal/engine"
)

// RulesKey is the meta key that records the SMART rules as seeded. The rules
// themselves are engine.SmartRules, seeded by the engine on load.
const RulesKey = engine.SmartRulesKey

// DiskHealthRuleName is the rule whose raise limit says when a health score
// is failing.
const DiskHealthRuleName = "Disk health low"

// DefaultFailingBelow is the failing score when no rule gives one: the raise
// limit "Disk health low" is seeded with.
const DefaultFailingBelow = 60

var belowRe = regexp.MustCompile(`^\s*\[VALUE\]\s*<\s*(-?[0-9]+(?:\.[0-9]+)?)\s*$`)

// FailingBelow reads the failing score out of the "Disk health low" rule: a
// score under its raise limit fails. ok is false when the rule is not in the
// list, is off, or its raise is not a plain "[VALUE] < n".
func FailingBelow(rules []engine.Rule) (limit float64, ok bool) {
	for _, r := range rules {
		if r.Name != DiskHealthRuleName || !r.Enabled {
			continue
		}
		m := belowRe.FindStringSubmatch(strings.TrimSpace(r.Raise))
		if m == nil {
			return 0, false
		}
		v, err := strconv.ParseFloat(m[1], 64)
		return v, err == nil
	}
	return 0, false
}
