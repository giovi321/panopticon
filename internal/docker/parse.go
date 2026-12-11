package docker

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Container is one container of a host's list, from either source.
type Container struct {
	Name    string
	Image   string
	State   string // running, exited, restarting, paused, created, dead, removing
	Health  string // healthy, unhealthy, starting, or "" / none without a healthcheck
	Project string
	Update  *bool

	// Full marks an entry of the panopticon/containers topic: the fields
	// below are known. From the docker_containers attributes they are not.
	Full          bool
	ID            string
	ExitCode      int
	RestartPolicy string
	RestartCount  int
	Started       string
	Service       string
	OneOff        bool
	WorkingDir    string
	Labels        map[string]string
}

// List is one host's container list.
type List struct {
	Containers []Container
	// Complete is true when the list names every container on the host, so a
	// container missing from it is gone.
	Complete bool
	// Topic is true for the panopticon/containers topic.
	Topic bool
}

// Source names.
const (
	// AttributesKey is the server-status-go item whose attributes carry the
	// container list (K0).
	AttributesKey = "docker/docker_containers"
	// TopicName is the agent contract topic after <base>/<node>/panopticon/.
	TopicName = "containers"
)

type wireAttr struct {
	Containers []struct {
		Name    string `json:"name"`
		Image   string `json:"image"`
		State   string `json:"state"`
		Health  string `json:"health"`
		Project string `json:"project"`
		Update  bool   `json:"update"`
	} `json:"containers"`
	Omitted *int `json:"omitted"`
}

// ParseAttributes reads the attributes of docker/docker_containers:
// {"containers": [...], "omitted": n}. The list is complete only when
// omitted is absent or 0: the agent drops trailing containers to stay under
// Home Assistant's attribute size limit.
func ParseAttributes(payload []byte) (List, error) {
	var w wireAttr
	if err := json.Unmarshal(payload, &w); err != nil {
		return List{}, err
	}
	if w.Containers == nil {
		return List{}, errors.New("no containers field")
	}
	l := List{Complete: w.Omitted == nil || *w.Omitted == 0}
	for _, c := range w.Containers {
		if strings.TrimSpace(c.Name) == "" {
			l.Complete = false
			continue
		}
		up := c.Update
		l.Containers = append(l.Containers, Container{Name: c.Name, Image: c.Image, State: c.State,
			Health: c.Health, Project: c.Project, Update: &up})
	}
	return l, nil
}

type wireTopic struct {
	V          int  `json:"v"`
	Complete   bool `json:"complete"`
	Omitted    int  `json:"omitted"`
	Containers []struct {
		ID            string            `json:"id"`
		Name          string            `json:"name"`
		Image         string            `json:"image"`
		State         string            `json:"state"`
		Health        string            `json:"health"`
		ExitCode      int               `json:"exit_code"`
		RestartPolicy string            `json:"restart_policy"`
		RestartCount  int               `json:"restart_count"`
		Started       string            `json:"started"`
		Project       string            `json:"project"`
		Service       string            `json:"service"`
		OneOff        bool              `json:"oneoff"`
		WorkingDir    string            `json:"working_dir"`
		Update        *bool             `json:"update"`
		Labels        map[string]string `json:"labels"`
	} `json:"containers"`
}

// ContractVersion is the highest topic version understood.
const ContractVersion = 1

// ParseTopic reads the retained panopticon/containers payload of the agent
// contract ("v": 1). A higher version is refused whole.
func ParseTopic(payload []byte) (List, error) {
	var w wireTopic
	if err := json.Unmarshal(payload, &w); err != nil {
		return List{}, err
	}
	if w.V < 1 || w.V > ContractVersion {
		return List{}, fmt.Errorf("unknown version %d", w.V)
	}
	if w.Containers == nil {
		return List{}, errors.New("no containers field")
	}
	l := List{Topic: true, Complete: w.Complete && w.Omitted == 0}
	for _, c := range w.Containers {
		if strings.TrimSpace(c.Name) == "" {
			l.Complete = false
			continue
		}
		l.Containers = append(l.Containers, Container{Name: c.Name, Image: c.Image, State: c.State,
			Health: c.Health, Project: c.Project, Update: c.Update, Full: true, ID: c.ID, ExitCode: c.ExitCode,
			RestartPolicy: c.RestartPolicy, RestartCount: c.RestartCount, Started: c.Started, Service: c.Service,
			OneOff: c.OneOff, WorkingDir: c.WorkingDir, Labels: c.Labels})
	}
	return l, nil
}

// running reports whether the container counts as running.
func (c Container) running() bool { return c.State == "running" }

// stopped reports whether the container has stopped: exited, created or dead.
func (c Container) stopped() bool {
	switch c.State {
	case "exited", "created", "dead":
		return true
	}
	return false
}

// watched is false for a container labelled panopticon.watch: "false": it
// gets no issue items.
func (c Container) watched() bool {
	return !strings.EqualFold(strings.TrimSpace(c.Labels["panopticon.watch"]), "false")
}

// expected reports whether the container is meant to run, and whether that
// is known. Only the topic carries the restart policy: always and
// unless-stopped mean run, on-failure means run after a failed exit; no
// policy, "no" and one-off containers (compose run) are not expected.
func (c Container) expected() (want, known bool) {
	if !c.Full {
		return false, false
	}
	if c.OneOff || !c.watched() {
		return false, true
	}
	switch c.RestartPolicy {
	case "always", "unless-stopped":
		return true, true
	case "on-failure":
		return c.ExitCode != 0, true
	}
	return false, true
}
