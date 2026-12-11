package engine

import (
	"strconv"
	"strings"

	"github.com/giovi321/panopticon/internal/state"
)

// DockerRulesKey is the meta key that records the Docker rules as seeded.
const DockerRulesKey = "rules_seeded_docker"

// DockerRules are the default container and stack rules (DECISIONS
// 2026-12-08, Docker). They are seeded once per database, also into a
// database seeded before they existed, without touching other rules:
//
//   - Container unhealthy and Container restarting are on
//   - Container down is off: its item exists only for containers whose
//     agent sends the restart policy (panopticon/containers), and the owner
//     turns it on once the agents do
//   - Container image update available is on, as a daily 08:00 digest, and
//     never gets a vault note: an update waits for the owner, it is not an
//     incident
//   - Stack down is on: a stack is down only when a member is known to be
//     meant to run (restart policy) and none of those runs, so without the
//     topic it never raises
func DockerRules() []Rule {
	containers := []string{"container"}
	return []Rule{
		{Name: "Container unhealthy", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "container/healthy", Kinds: containers},
			Raise: "[VALUE] == 0", RaiseFor: "2m", Clear: "[VALUE] == 1", ClearFor: "2m", Severity: SevWarning, Enabled: true},
		{Name: "Container restarting", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "container/restarting", Kinds: containers},
			Raise: "[VALUE] == 1", RaiseFor: "5m", Clear: "[VALUE] == 0", ClearFor: "5m", Severity: SevWarning, Enabled: true},
		{Name: "Container down", Type: TypeThreshold, Selector: Selector{Node: "*", Key: "container/down", Kinds: containers},
			Raise: "[VALUE] == 1", RaiseFor: "2m", Clear: "[VALUE] == 0", ClearFor: "1m", Severity: SevWarning, Enabled: false},
		{Name: "Container image update available", Type: TypeThreshold,
			Selector: Selector{Node: "*", Key: "container/update_available", Kinds: containers},
			Raise:    "[VALUE] == 1", RaiseFor: "0s", Clear: "[VALUE] == 0", ClearFor: "0s", Severity: SevWarning, Enabled: true,
			Digest: "daily 08:00", Track: TrackNever, Triage: TriageOff, Informational: true},
		{Name: "Stack down", Type: TypeAvailability, Selector: Selector{Node: "*", Kinds: []string{"stack"}},
			RaiseFor: "2m", ClearFor: "1m", Severity: SevCritical, Enabled: true},
	}
}

// ruleSetSeeder is a repo that can seed a named set of rules once.
type ruleSetSeeder interface {
	SeedRuleSet(key string, rs []Rule) error
}

// composeService reads the service out of a compose container name,
// <project>-<service>-<n> (or with underscores, as compose v1 named them),
// and returns the name unchanged when it does not have that shape.
func composeService(name, project string) string {
	for _, sep := range []string{"-", "_"} {
		rest, ok := strings.CutPrefix(name, project+sep)
		if !ok {
			continue
		}
		i := strings.LastIndex(rest, sep)
		if i <= 0 {
			continue
		}
		if _, err := strconv.Atoi(rest[i+1:]); err == nil {
			return rest[:i]
		}
	}
	return name
}

// containerPhrase is what a container rule's issue says, by item key.
var containerPhrase = map[string]string{
	"container/healthy":          "unhealthy",
	"container/restarting":       "restarting",
	"container/down":             "down",
	"container/running":          "not running",
	"container/update_available": "image update available",
}

// containerTitle names host, compose project and container, as the finger
// sign does: "nimbus / toolbox / gitea restarting". The compose
// service stands for the container: as the agent reports it, or read out of
// the container name. ok is false
// for anything but a container's own bool items.
func containerTitle(st interface {
	Items(node string) []state.Item
}, n state.Node, it state.Item) (string, bool) {
	phrase, ok := containerPhrase[it.Key]
	if !ok || n.Kind != "container" {
		return "", false
	}
	name := n.Name
	if name == "" {
		name = n.ID
	}
	var project, service string
	for _, x := range st.Items(n.ID) {
		switch x.Key {
		case "container/project":
			project = x.Value
		case "container/service":
			service = x.Value
		}
	}
	if service != "" {
		name = service
	} else if project != "" {
		name = composeService(name, project)
	}
	parts := []string{}
	if n.Parent != "" {
		parts = append(parts, n.Parent)
	}
	if project != "" {
		parts = append(parts, project)
	}
	parts = append(parts, name+" "+phrase)
	return strings.Join(parts, " / "), true
}
