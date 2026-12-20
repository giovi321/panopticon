package engine

// KernelRulesKey is the meta key that records the kernel log rules as seeded.
const KernelRulesKey = "rules_seeded_kernel"

// KernelRules are the default rules on the items the server-status agent's
// kernel collector publishes. They are seeded once per database, also into
// a database seeded before they existed, without touching other rules; a
// deleted one is not recreated. The selectors start with `*/` rather than
// `disk-*/` so the item of a port with no disk mapped, component
// `ata-<port>`, raises too. They carry no kind filter (agent nodes may be a
// host, a vm or a container) and no routes: channel ids belong to an
// install, which sets them on the rule. They carry no gate field because
// the per-rule gate is not built yet; the gate migration defaults every
// rule to `ai`.
func KernelRules() []Rule {
	return []Rule{
		{Name: "Disk link errors", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "*/ata_link_errors_recent"},
			Raise: "[VALUE] > 0", RaiseFor: "0s", Clear: "[VALUE] == 0", ClearFor: "5m",
			Severity: SevWarning, Enabled: true},
		{Name: "Disk dropped by kernel", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "*/ata_disabled_recent"},
			Raise: "[VALUE] > 0", RaiseFor: "0s", Clear: "[VALUE] == 0", ClearFor: "5m",
			Severity: SevCritical, Enabled: true},
		{Name: "Kernel log unreadable", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "kernel_log/readable"},
			Raise: "[VALUE] == false", RaiseFor: "15m", Clear: "[VALUE] == true", ClearFor: "0s",
			Severity: SevWarning, Enabled: true},
	}
}
