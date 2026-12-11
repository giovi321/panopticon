package api_test

import (
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/docker"
	"github.com/giovi321/panopticon/internal/state"
)

func TestContainersAndMapDetail(t *testing.T) {
	r := newRig(t, nil)
	r.st.Observe(state.Observation{Node: "nimbus", Key: "cpu_usage", Source: "server-status", Raw: "3", At: r.now})
	tr := &docker.Tracker{State: r.st, Map: r.m, Now: func() time.Time { return r.now }}
	tr.Topic("nimbus", []byte(`{"v":1,"complete":true,"containers":[
		{"id":"a1","name":"toolbox-paperless-1","image":"paperless:4","state":"running","health":"unhealthy","restart_policy":"always","restart_count":2,"project":"toolbox","update":true},
		{"id":"b2","name":"toolbox-vaultwarden-1","image":"vaultwarden:5","state":"exited","health":"none","exit_code":137,"restart_policy":"always","project":"toolbox"},
		{"id":"c3","name":"certbot","image":"certbot","state":"exited","health":"none","restart_policy":"no"}]}`), false)

	type c struct {
		ID, Name, State, Docker, Health, Detail string
		Update                                  *bool
		RestartCount                            *int
	}
	type s struct {
		ID, Name, State, Stack, Detail string
		Total, Running, Unhealthy      int
		Containers                     []c
	}
	type h struct {
		ID         string
		Stacks     []s
		Containers []c
	}
	out := decode[struct{ Hosts []h }](t, r.do("GET", "/api/containers", ""))
	if len(out.Hosts) != 1 || out.Hosts[0].ID != "nimbus" {
		t.Fatalf("hosts %+v", out.Hosts)
	}
	host := out.Hosts[0]
	if len(host.Stacks) != 1 || len(host.Containers) != 1 || host.Containers[0].Name != "certbot" {
		t.Fatalf("host %+v", host)
	}
	st := host.Stacks[0]
	if st.ID != "nimbus.stack.toolbox" || st.Stack != "degraded" || st.Total != 2 || st.Running != 1 ||
		st.Unhealthy != 1 || st.Detail != "1 of 2 running, 1 unhealthy" || len(st.Containers) != 2 {
		t.Fatalf("stack %+v", st)
	}
	paperless, vaultwarden := st.Containers[0], st.Containers[1]
	if vaultwarden.State != "down" || vaultwarden.Detail != "exited (137)" {
		t.Errorf("vaultwarden %+v", vaultwarden)
	}
	if paperless.Health != "unhealthy" || paperless.Detail != "unhealthy" || paperless.Update == nil || !*paperless.Update ||
		paperless.RestartCount == nil || *paperless.RestartCount != 2 {
		t.Errorf("paperless %+v", paperless)
	}
	if host.Containers[0].State != "unknown" || host.Containers[0].Detail != "exited (0)" {
		t.Errorf("certbot %+v", host.Containers[0])
	}

	m := r.do("GET", "/api/map", "").Body.String()
	for _, want := range []string{`"kind":"stack"`, `"type":"member_of"`, `"origin":"docker"`, `"detail":"1 of 2 running, 1 unhealthy"`} {
		if !strings.Contains(m, want) {
			t.Errorf("map lacks %s", want)
		}
	}
}
