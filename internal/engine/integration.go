package engine

// IntegrationRulesKey is the meta key that records the integration rules as
// seeded.
const IntegrationRulesKey = "rules_seeded_integration"

// IntegrationRules are the default integration rules (DECISIONS 2026-12-08,
// Integration failing). They are seeded once per database, also into a
// database seeded before they existed, without touching other rules.
//
// Integration failing raises a warning when an instance's failing flag
// (integration/<id>/failing, true while the instance is in error) holds for
// 10 minutes. The flag sits on the node the instance is attached to
// (attach_node), else on the instance's own node integration.<id>, so the
// issue has a node either way. It closes once the flag has been false for
// 2 minutes. Track and triage are left at their defaults, like the Docker
// health rules.
func IntegrationRules() []Rule {
	return []Rule{
		{Name: "Integration failing", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "integration/*/failing"},
			Raise: "[VALUE] == 1", RaiseFor: "10m", Clear: "[VALUE] == 0", ClearFor: "2m", Severity: SevWarning, Enabled: true},
	}
}
