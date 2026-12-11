package engine_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/docker"
	"github.com/giovi321/panopticon/internal/engine"
)

// dockerEnv runs the fold scenarios of the real map with a compose stack on
// nimbus (a VM of ORION) reported through the containers topic.
type dockerEnv struct {
	*foldEnv
	tr    *docker.Tracker
	state map[string]string // container name -> docker state
	sent  bool              // whether the host still sends its list
	names []string
}

func newDockerEnv(t *testing.T) *dockerEnv {
	e := &dockerEnv{foldEnv: newFoldEnv(t), state: map[string]string{}, sent: true,
		names: []string{"toolbox-paperless-1", "toolbox-vaultwarden-1"}}
	for _, r := range engine.DockerRules() {
		e.rule(r) // every Docker rule on, Container down included
	}
	e.tr = &docker.Tracker{State: e.st, Map: e.m, Now: e.clock}
	for _, n := range e.names {
		e.state[n] = "running"
	}
	e.feed()
	e.run(time.Minute)
	if ps := e.issues(true); len(ps) != 0 {
		t.Fatalf("issues before any fault: %+v", ps)
	}
	return e
}

func (e *dockerEnv) feed() {
	if !e.sent {
		return
	}
	type c struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		State         string `json:"state"`
		Health        string `json:"health"`
		ExitCode      int    `json:"exit_code"`
		RestartPolicy string `json:"restart_policy"`
		Project       string `json:"project"`
	}
	cs := []c{}
	for _, n := range e.names {
		st, ok := e.state[n]
		if !ok {
			continue // removed by compose down
		}
		code := 0
		if st == "exited" {
			code = 1
		}
		cs = append(cs, c{ID: n[:4], Name: n, State: st, Health: "none", ExitCode: code, RestartPolicy: "unless-stopped", Project: "toolbox"})
	}
	b, _ := json.Marshal(map[string]any{"v": 1, "complete": true, "containers": cs})
	e.tr.Topic("nimbus", b, false)
}

// run advances in 15 s steps; the host sends its list at every step.
func (e *dockerEnv) run(d time.Duration) {
	for end := e.now.Add(d); e.now.Before(end); {
		e.advanceBy(step, step)
		e.feed()
		e.eng.Evaluate()
	}
}

func (e *dockerEnv) summary() []string {
	var out []string
	for _, p := range e.open() {
		out = append(out, p.Node+": "+p.Title+" ["+strings.Join(p.Children, ", ")+"]")
	}
	return out
}

func TestDockerOneContainerDownOpensAlone(t *testing.T) {
	e := newDockerEnv(t)
	e.state["toolbox-vaultwarden-1"] = "exited"
	e.run(10 * time.Minute)
	p := e.only("nimbus.toolbox-vaultwarden-1")
	if !strings.Contains(p.Title, "Down") && !strings.Contains(p.Title, "down") {
		t.Fatalf("title %q", p.Title)
	}
}

func TestDockerWholeStackDownFoldsItsContainers(t *testing.T) {
	e := newDockerEnv(t)
	e.state["toolbox-vaultwarden-1"] = "exited"
	e.state["toolbox-paperless-1"] = "exited"
	e.run(10 * time.Minute)
	p := e.only("nimbus.stack.toolbox")
	if len(p.Children) != 2 {
		t.Fatalf("stack issue folds %v, want both containers (%v)", p.Children, e.summary())
	}
}

func TestDockerHostDownFoldsEverything(t *testing.T) {
	e := newDockerEnv(t)
	e.setDown("nimbus")
	e.sent = false // the VM is off: its agent sends nothing
	e.run(10 * time.Minute)
	e.only("nimbus")
	for _, id := range []string{"nimbus.toolbox-vaultwarden-1", "nimbus.stack.toolbox"} {
		n, _ := e.st.Node(id)
		if got := e.st.NodeState(n); got != "unknown" {
			t.Errorf("%s reads %q under a down host, want unknown", id, got)
		}
	}
}

func TestDockerComposeDownClearsAndForgets(t *testing.T) {
	e := newDockerEnv(t)
	e.state["toolbox-vaultwarden-1"] = "exited"
	e.run(10 * time.Minute)
	e.only("nimbus.toolbox-vaultwarden-1")
	// compose down: the stack leaves the list. Gone is not down: the
	// issue clears and nothing new opens.
	delete(e.state, "toolbox-vaultwarden-1")
	delete(e.state, "toolbox-paperless-1")
	e.run(5 * time.Minute)
	if ps := e.open(); len(ps) != 0 {
		t.Fatalf("open after compose down: %v", e.summary())
	}
	// A week later the gone nodes are forgotten, through the engine.
	e.tr.Forget = func(id string) error { return e.eng.ForgetNode(id, e.db.DeleteNode) }
	e.now = e.now.Add(docker.DefaultForgetAfter)
	f, _ := e.tr.Sweep()
	if len(f) != 3 {
		t.Fatalf("forgotten %v", f)
	}
	if _, ok := e.st.Node("nimbus.stack.toolbox"); ok {
		t.Fatalf("stack still there")
	}
}

func TestDockerIssueTitleNamesHostStackService(t *testing.T) {
	e := newDockerEnv(t)
	e.state["toolbox-vaultwarden-1"] = "exited"
	e.run(10 * time.Minute)
	p := e.only("nimbus.toolbox-vaultwarden-1")
	if p.Title != "nimbus / toolbox / vaultwarden down" {
		t.Fatalf("title %q", p.Title)
	}
}
