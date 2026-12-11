package demo

import (
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/bindings"
	"github.com/giovi321/panopticon/internal/state"
)

// SeedBindings gives -demo a few bound map nodes, once: photos bound to its
// host's agent and a systemd unit, dns and mqtt to their probes, and ci to
// a container that has since disappeared, so the panel's warning shows.
// restic stays unbound with a suggestion (its unit is in the failed list of
// kestrel); the rest stay unbound. Each start puts the sample unit lists and
// the probe values into the state again.
func SeedBindings(st *state.State, svc *bindings.Service, now time.Time) error {
	units := map[string][]string{"nimbus": {}, "kestrel": {"restic.service"}}
	for host, list := range units {
		if _, ok := st.Node(host); !ok {
			continue
		}
		st.SetItemMeta(host, bindings.FailedListKey, state.SourceServerStatus, state.Meta{Name: "Failed systemd units", Kind: state.KindText})
		st.Observe(state.Observation{Node: host, Key: bindings.FailedListKey, Source: state.SourceServerStatus,
			Raw: strings.Join(list, ","), Kind: state.KindText, At: now})
		attrs := `{"units":[]}`
		if len(list) > 0 {
			attrs = `{"units":["` + strings.Join(list, `","`) + `"]}`
		}
		st.SetItemAttributes(host, bindings.FailedListKey, state.SourceServerStatus, []byte(attrs))
	}
	for _, p := range []struct{ node, name string }{{"mqtt", "TCP 1883 answers"}, {"dns", "TCP 53 answers"}} {
		if _, ok := st.Node(p.node); ok {
			st.SetItemMeta(p.node, "probe/tcp/up", state.SourceProbe, state.Meta{Name: p.name, Kind: state.KindBool})
			st.Observe(state.Observation{Node: p.node, Key: "probe/tcp/up", Source: state.SourceProbe, Raw: "true", Kind: state.KindBool, At: now})
		}
	}

	seeded := func(node string) bool {
		bs, err := svc.Bindings(node)
		return err != nil || len(bs) > 0
	}
	if !seeded("photos") {
		if _, err := svc.Set("photos", []string{"agent:nimbus", "unit:nimbus/docker.service"}, "demo"); err != nil {
			return err
		}
	}
	if !seeded("dns") {
		if _, err := svc.Set("dns", []string{"probe:dns/tcp"}, "demo"); err != nil {
			return err
		}
	}
	if !seeded("mqtt") {
		if _, err := svc.Set("mqtt", []string{"probe:mqtt/tcp"}, "demo"); err != nil {
			return err
		}
	}
	if !seeded("ci") {
		const gone = "pike.runner"
		st.EnsureNode(gone, "container", bindings.DockerSource)
		st.SetNodeInfo(gone, "runner", "pike", bindings.DockerSource)
		st.SetAvailability(gone, bindings.DockerSource, true)
		if _, err := svc.Set("ci", []string{"docker:" + gone}, "demo"); err != nil {
			return err
		}
		st.Forget(gone)
	}
	return nil
}
