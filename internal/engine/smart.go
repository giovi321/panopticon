package engine

// SmartRulesKey is the meta key that records the SMART rules as seeded.
const SmartRulesKey = "rules_seeded_smart"

// SmartRules are the default rules on the items internal/smartreview derives
// on the host node: the review verdict of a disk, the overdue self-test, the
// failed test runner and a redundancy group that has lost its margin. They
// are seeded once per database, also into a database seeded before they
// existed, without touching other rules; a deleted one is not recreated.
// Triage is off: the review already is the analysis, and a triage run would
// pay for it twice. The verdict issue clears the moment a later review gives
// a lower verdict, and when the drive is replaced the item is retired with
// the clear value, so the issue closes.
func SmartRules() []Rule {
	return []Rule{
		{Name: "SMART replace verdict", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "disk-*/smart_verdict", Kinds: []string{"host"}},
			Raise: "[VALUE] >= 2", RaiseFor: "0s", Clear: "[VALUE] < 2", ClearFor: "0s", Worse: "[VALUE] >= 3", WorseFor: "0s",
			Severity: SevWarning, Enabled: true, Triage: TriageOff},
		{Name: "SMART review failed", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "disk-*/smart_verdict", Kinds: []string{"host"}},
			Raise: "[VALUE] < 0", RaiseFor: "0s", Clear: "[VALUE] >= 0", ClearFor: "0s",
			Severity: SevWarning, Enabled: true, Triage: TriageOff},
		{Name: "SMART test overdue", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "disk-*/smart_test_overdue", Kinds: []string{"host"}},
			Raise: "[VALUE] == 1", RaiseFor: "1h", Clear: "[VALUE] == 0", ClearFor: "0s",
			Severity: SevWarning, Enabled: true, Triage: TriageOff},
		{Name: "SMART test runner failed", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "smart-tests/runner_failed", Kinds: []string{"host"}},
			Raise: "[VALUE] == 1", RaiseFor: "5m", Clear: "[VALUE] == 0", ClearFor: "0s",
			Severity: SevWarning, Enabled: true, Triage: TriageOff},
		{Name: "SMART redundancy at risk", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "*/smart_group_at_risk", Kinds: []string{"host"}},
			Raise: "[VALUE] == 1", RaiseFor: "0s", Clear: "[VALUE] == 0", ClearFor: "0s",
			Severity: SevCritical, Enabled: true, Triage: TriageOff},
	}
}
