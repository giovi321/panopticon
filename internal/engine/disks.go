package engine

// DiskRulesKey is the meta key that records the disk rules as seeded.
const DiskRulesKey = "rules_seeded_disks"

// DiskRules are the default disk rules. They are seeded once per database,
// also into a database seeded before they existed, without touching other
// rules; a deleted one is not recreated.
//
// Disk health low selects the derived item <component>/disk_health_score
// that internal/disks writes on the host node of every physical disk (0 to
// 100, see DECISIONS 2026-12-09, disk health score). It raises a warning
// when the score stays below 60 for 5 minutes, turns critical below 30, and
// closes once the score is 60 or more for 5 minutes. It is on: a failing
// disk is what the monitoring is for, and the score only drops on a failed
// SMART status, a failed self-test or error counters that already mean
// trouble. Track and triage stay at their defaults.
func DiskRules() []Rule {
	return []Rule{
		{Name: "Disk health low", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "disk-*/disk_health_score", Kinds: []string{"host"}},
			Raise: "[VALUE] < 60", RaiseFor: "5m", Clear: "[VALUE] >= 60", ClearFor: "5m", Worse: "[VALUE] < 30", WorseFor: "5m",
			Severity: SevWarning, Enabled: true},
	}
}
