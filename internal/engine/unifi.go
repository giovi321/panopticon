package engine

// UnifiRulesKey is the meta key that records the UniFi rules as seeded.
const UnifiRulesKey = "rules_seeded_unifi"

// UnifiRules are the default UniFi rules. They are seeded once per
// database, also into a database seeded before they existed, without
// touching other rules; a deleted one is not recreated.
//
//   - Network device firmware update available is on, informational, as a
//     daily 08:00 digest, like the container image update rule: a firmware
//     update waits for the owner, it is not an incident
//   - Network device offline is on for the nodes the unifi integration
//     declares (kind device, tag unifi). "Machine unreachable" selects the
//     kinds host and vm only, so it never sees a gateway, switch or access
//     point. The selector names the tag, so devices of other sources (kind
//     device as well) are not caught
func UnifiRules() []Rule {
	sel := func(key string) Selector {
		return Selector{Node: "*", Key: key, Kinds: []string{"device"}, Tags: []string{"unifi"}}
	}
	return []Rule{
		{Name: "Network device firmware update available", Type: TypeThreshold, Selector: sel("unifi/*firmware_update_available"),
			Raise: "[VALUE] == 1", RaiseFor: "0s", Clear: "[VALUE] == 0", ClearFor: "0s", Severity: SevWarning, Enabled: true,
			Digest: "daily 08:00", Track: TrackNever, Triage: TriageOff, Informational: true},
		{Name: "Network device offline", Type: TypeAvailability, Selector: sel(""),
			RaiseFor: "2m", ClearFor: "1m", Severity: SevWarning, Enabled: true},
	}
}
