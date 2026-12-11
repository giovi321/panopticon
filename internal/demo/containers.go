package demo

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

// ContainerLists takes a host's container list; docker.Tracker implements it.
type ContainerLists interface {
	Attributes(host string, payload []byte, retained bool)
	Topic(host string, payload []byte, retained bool)
}

type demoContainer struct {
	name, image, state, health, project string
	update                              bool
	policy                              string
	restarts, exit                      int
	startedAgo                          time.Duration
}

// Sample hosts: nimbus sends the panopticon/containers topic (restart
// policy, restart count), wren sends the docker_containers
// attributes of today's agents, heron and finch are down and their lists are a retained
// replay, so its containers read unknown.
var demoNimbus = []demoContainer{
	{name: "traefik", image: "traefik:v3.2", state: "running", health: "healthy", project: "traefik", policy: "unless-stopped", startedAgo: 12 * 24 * time.Hour},
	{name: "immich-server", image: "ghcr.io/immich-app/immich-server:v1.120", state: "running", health: "healthy", project: "immich", policy: "unless-stopped", startedAgo: 6 * 24 * time.Hour},
	{name: "immich-ml", image: "ghcr.io/immich-app/immich-machine-learning:v1.120", state: "restarting", project: "immich", policy: "unless-stopped", exit: 139, restarts: 14, startedAgo: 4 * time.Minute},
	{name: "immich-db", image: "tensorchord/pgvecto-rs:pg16-v0.3.0", state: "running", health: "healthy", project: "immich", policy: "unless-stopped", startedAgo: 6 * 24 * time.Hour},
	{name: "immich-redis", image: "redis:7", state: "running", health: "healthy", project: "immich", policy: "unless-stopped", startedAgo: 6 * 24 * time.Hour},
	{name: "paperless-web", image: "ghcr.io/paperless-ngx/paperless-ngx:2.13", state: "running", health: "unhealthy", project: "paperless", policy: "unless-stopped", startedAgo: 3 * time.Hour},
	{name: "paperless-db", image: "postgres:16", state: "running", health: "healthy", project: "paperless", policy: "unless-stopped", startedAgo: 12 * 24 * time.Hour},
	{name: "paperless-broker", image: "redis:7", state: "running", health: "healthy", project: "paperless", policy: "unless-stopped", startedAgo: 12 * 24 * time.Hour},
	{name: "vaultwarden", image: "vaultwarden/server:1.32", state: "running", health: "healthy", project: "vaultwarden", policy: "unless-stopped", startedAgo: 12 * 24 * time.Hour},
	{name: "gitea", image: "gitea/gitea:1.22", state: "running", health: "healthy", project: "gitea", policy: "unless-stopped", startedAgo: 9 * 24 * time.Hour},
	{name: "gitea-db", image: "postgres:16", state: "running", health: "healthy", project: "gitea", policy: "unless-stopped", startedAgo: 9 * 24 * time.Hour},
	{name: "grafana", image: "grafana/grafana:11.3", state: "running", health: "healthy", project: "grafana", policy: "unless-stopped", update: true, startedAgo: 12 * 24 * time.Hour},
	{name: "uptime-kuma", image: "louislam/uptime-kuma:1", state: "running", health: "healthy", project: "uptime-kuma", policy: "unless-stopped", startedAgo: 12 * 24 * time.Hour},
	{name: "homepage", image: "ghcr.io/gethomepage/homepage:v0.9", state: "running", project: "homepage", policy: "unless-stopped", startedAgo: 12 * 24 * time.Hour},
}

var demoWren = []demoContainer{
	{name: "adguard", image: "adguard/adguardhome:v0.107", state: "running", health: "healthy", project: "dns"},
	{name: "nanomq", image: "emqx/nanomq:0.22", state: "running", project: "mqtt"},
}

var demoFinch = []demoContainer{
	{name: "octoprint", image: "octoprint/octoprint:1.10", state: "running", project: "printing"},
	{name: "esphome", image: "esphome/esphome:2024.11", state: "running", project: "printing"},
}

var demoHeron = []demoContainer{
	{name: "dev-db", image: "postgres:16", state: "running", project: "dev"},
}

func attrPayload(cs []demoContainer) []byte {
	type c struct {
		Name    string `json:"name"`
		Image   string `json:"image"`
		State   string `json:"state"`
		Health  string `json:"health"`
		Project string `json:"project,omitempty"`
		Update  bool   `json:"update,omitempty"`
	}
	out := struct {
		Containers []c `json:"containers"`
	}{}
	for _, x := range cs {
		out.Containers = append(out.Containers, c{x.name, x.image, x.state, x.health, x.project, x.update})
	}
	b, _ := json.Marshal(out)
	return b
}

func topicPayload(cs []demoContainer, now time.Time) []byte {
	type c struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		Image         string `json:"image"`
		State         string `json:"state"`
		Health        string `json:"health"`
		ExitCode      int    `json:"exit_code"`
		RestartPolicy string `json:"restart_policy"`
		RestartCount  int    `json:"restart_count"`
		Started       string `json:"started,omitempty"`
		Project       string `json:"project,omitempty"`
		OneOff        bool   `json:"oneoff"`
		Update        bool   `json:"update"`
	}
	out := struct {
		V          int    `json:"v"`
		At         string `json:"at"`
		Complete   bool   `json:"complete"`
		Containers []c    `json:"containers"`
	}{V: 1, At: now.Format(time.RFC3339), Complete: true}
	for i, x := range cs {
		h := x.health
		if h == "" {
			h = "none"
		}
		out.Containers = append(out.Containers, c{ID: "3f2a9c1e7b" + strconv.Itoa(10+i), Name: x.name, Image: x.image,
			State: x.state, Health: h, ExitCode: x.exit, RestartPolicy: x.policy, RestartCount: x.restarts,
			Started: now.Add(-x.startedAgo).Format(time.RFC3339), Project: x.project, Update: x.update})
	}
	b, _ := json.Marshal(out)
	return b
}

func hostDocker(st *state.State, host string, cs []demoContainer, at time.Time) {
	running, unhealthy, restarting, updates := 0, 0, 0, 0
	for _, c := range cs {
		switch c.state {
		case "running":
			running++
		case "restarting":
			restarting++
		}
		if c.health == "unhealthy" {
			unhealthy++
		}
		if c.update {
			updates++
		}
	}
	obs := func(key string, v int) {
		st.Observe(state.Observation{Node: host, Key: key, Source: "server-status", Raw: strconv.Itoa(v), Kind: state.KindNumber, At: at})
	}
	st.EnsureNode(host, "host", "server-status")
	st.SetAvailability(host, "server-status", true)
	obs("docker/docker_containers", len(cs))
	obs("docker/docker_running", running)
	obs("docker/docker_unhealthy", unhealthy)
	obs("docker/docker_restarting", restarting)
	obs("docker/docker_updates_available", updates)
}

// RunContainers feeds the sample container lists of -demo through the real
// Docker path every 30 s, so the Status and Map screens show containers and
// compose stacks and the container rules have something to raise on.
func RunContainers(ctx context.Context, st *state.State, dk ContainerLists, now func() time.Time) {
	// The down host's list arrives once, retained, without a time.
	dk.Attributes("heron", attrPayload(demoHeron), true)
	dk.Attributes("finch", attrPayload(demoFinch), true)
	feed := func() {
		t := now()
		// The storage server reports too, so the container issues of its
		// neighbours open instead of folding into a stale node.
		st.Observe(state.Observation{Node: "orion", Key: "last_seen", Source: "server-status", Raw: t.Format(time.RFC3339), Kind: state.KindText, At: t})
		st.SetAvailability("orion", "server-status", true)
		hostDocker(st, "wren", demoWren, t)
		st.Observe(state.Observation{Node: "wren", Key: "cpu_usage", Source: "server-status", Raw: "22", At: t})
		st.Observe(state.Observation{Node: "wren", Key: "memory_used", Source: "server-status", Raw: "38", At: t})
		dk.Attributes("wren", attrPayload(demoWren), false)
		hostDocker(st, "nimbus", demoNimbus, t)
		dk.Topic("nimbus", topicPayload(demoNimbus, t), false)
	}
	feed()
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			feed()
		}
	}
}
