package api_test

import (
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/docker"
	"github.com/giovi321/panopticon/internal/ingest"
)

// agentContainers is a panopticon/containers payload as server-status-go
// v1.3.0 builds it (internal/panopticon/containers.go): every field it can
// send, health "none" without a healthcheck, restart_policy "no" when unset,
// created and finished times, allowlisted labels and the engine version.
const agentContainers = `{"v":1,"at":"2026-12-07T09:59:50Z","complete":true,"engine":"29.10.1","containers":[` +
	`{"id":"e862005c101e","name":"charming_ardinghelli","image":"sha256:4f1c0a2b3d4e","state":"exited","health":"none",` +
	`"exit_code":137,"restart_policy":"no","restart_count":0,"created":"2026-11-30T08:00:00Z",` +
	`"started":"2026-11-30T08:00:01Z","finished":"2026-11-30T09:00:00Z","oneoff":false},` +
	`{"id":"0a1b2c3d4e5f","name":"ollama-ollama-1","image":"ollama/ollama:latest","state":"running","health":"healthy",` +
	`"exit_code":0,"restart_policy":"unless-stopped","restart_count":4,"created":"2026-11-01T08:00:00Z",` +
	`"started":"2026-12-07T08:00:00Z","finished":"2026-12-07T07:59:00Z","project":"ollama","service":"ollama",` +
	`"oneoff":false,"working_dir":"/srv/compose/ollama","update":false,"labels":{"panopticon.group":"ai"}}]}`

func TestContainersFromAgentTopic(t *testing.T) {
	for _, retained := range []bool{true, false} {
		name := "live"
		if retained {
			name = "retained"
		}
		t.Run(name, func(t *testing.T) {
			r := newRig(t, nil)
			now := func() time.Time { return r.now }
			tr := &docker.Tracker{State: r.st, Map: r.m, Now: now}
			ss := &ingest.ServerStatus{Base: "server-status", Discovery: "homeassistant", State: r.st, Now: now, Map: r.m, Docker: tr}
			ss.Handle("server-status/pike/availability", []byte("online"), retained)
			ss.Handle("server-status/pike/panopticon/containers", []byte(agentContainers), retained)

			type c struct {
				Name          string
				RestartCount  *int
				ExitCode      *int
				RestartPolicy string
			}
			type s struct{ Containers []c }
			type h struct {
				ID         string
				Stacks     []s
				Containers []c
			}
			out := decode[struct{ Hosts []h }](t, r.do("GET", "/api/containers", ""))
			if len(out.Hosts) != 1 || out.Hosts[0].ID != "pike" {
				t.Fatalf("hosts %+v", out.Hosts)
			}
			got := map[string]c{}
			for _, x := range out.Hosts[0].Containers {
				got[x.Name] = x
			}
			for _, st := range out.Hosts[0].Stacks {
				for _, x := range st.Containers {
					got[x.Name] = x
				}
			}
			want := map[string]struct {
				restarts, exit int
				policy         string
			}{
				"charming_ardinghelli": {0, 137, "no"},
				"ollama-ollama-1":      {4, 0, "unless-stopped"},
			}
			for n, w := range want {
				x, ok := got[n]
				if !ok {
					t.Fatalf("%s missing: %+v", n, out.Hosts[0])
				}
				if x.RestartCount == nil || *x.RestartCount != w.restarts || x.ExitCode == nil || *x.ExitCode != w.exit ||
					x.RestartPolicy != w.policy {
					t.Errorf("%s: restartCount %v exitCode %v restartPolicy %q, want %d %d %q",
						n, x.RestartCount, x.ExitCode, x.RestartPolicy, w.restarts, w.exit, w.policy)
				}
			}
		})
	}
}
