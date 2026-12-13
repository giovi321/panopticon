package state

import (
	"time"
)

// FeatureSmartTests is the manifest feature that announces the scheduled
// SMART self-tests of the agent.
const FeatureSmartTests = "smart-tests"

// HasSmartTests says whether the agent's manifest names the smart-tests
// feature, that is, whether the agent can run scheduled self-tests.
func (a Agent) HasSmartTests() bool {
	for _, f := range a.Features {
		if f == FeatureSmartTests {
			return true
		}
	}
	return false
}

// SmartDisk is one disk of a run: waiting, testing (Progress in percent),
// finished (Result) or skipped.
type SmartDisk struct {
	Component string `json:"component"`
	Device    string `json:"device,omitempty"`
	Type      string `json:"type,omitempty"`
	State     string `json:"state"`
	Progress  int    `json:"progress,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Result    string `json:"result,omitempty"`
}

// RunView is what a node's agent says about its SMART test runner: from the
// retained state topic, updated by the live events. In memory only.
type RunView struct {
	Enabled   bool        `json:"enabled"`
	NextRun   string      `json:"nextRun,omitempty"`
	RunID     string      `json:"runId,omitempty"`
	RunState  string      `json:"runState,omitempty"`
	Disks     []SmartDisk `json:"disks,omitempty"`
	LastError string      `json:"lastError,omitempty"`
	At        time.Time   `json:"at,omitzero"`
}

// SmartEvent is one live event of the runner.
type SmartEvent struct {
	Event     string
	At        time.Time
	Run       string
	Component string
	Device    string
	Type      string
	Reason    string
	Result    string
	Message   string
	Disks     []string
}

func (v RunView) clone() RunView {
	v.Disks = append([]SmartDisk(nil), v.Disks...)
	return v
}

// SetSmartState replaces a node's run view with the state the agent
// published.
func (s *State) SetSmartState(node string, v RunView) {
	s.mu.Lock()
	if s.smartRuns == nil {
		s.smartRuns = map[string]RunView{}
	}
	s.smartRuns[node] = v.clone()
	s.mu.Unlock()
	s.notify()
}

// ClearSmartState drops a node's run view, for a state topic that was
// cleared.
func (s *State) ClearSmartState(node string) {
	s.mu.Lock()
	_, ok := s.smartRuns[node]
	delete(s.smartRuns, node)
	s.mu.Unlock()
	if ok {
		s.notify()
	}
}

// SmartRun returns a node's run view; false when the node sent none.
func (s *State) SmartRun(node string) (RunView, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.smartRuns[node]
	return v.clone(), ok
}

// ApplySmartEvent updates a node's run view with a live event. The state
// topic stays the authority: its next copy replaces what events built.
func (s *State) ApplySmartEvent(node string, e SmartEvent) {
	s.mu.Lock()
	if s.smartRuns == nil {
		s.smartRuns = map[string]RunView{}
	}
	v := s.smartRuns[node].clone()
	disk := func(component string) *SmartDisk {
		for i := range v.Disks {
			if v.Disks[i].Component == component {
				return &v.Disks[i]
			}
		}
		v.Disks = append(v.Disks, SmartDisk{Component: component, State: "waiting"})
		return &v.Disks[len(v.Disks)-1]
	}
	switch e.Event {
	case "run_started":
		v.RunID, v.RunState, v.Disks = e.Run, "running", nil
		for _, c := range e.Disks {
			v.Disks = append(v.Disks, SmartDisk{Component: c, State: "waiting"})
		}
	case "test_started":
		d := disk(e.Component)
		d.State, d.Device, d.Type, d.Reason, d.Progress = "testing", e.Device, e.Type, "", 0
	case "test_deferred":
		d := disk(e.Component)
		d.State, d.Reason = "waiting", e.Reason
	case "test_finished":
		d := disk(e.Component)
		d.State, d.Result, d.Reason, d.Progress = "finished", e.Result, "", 0
	case "run_finished":
		v.RunState = "finished"
	case "runner_error":
		if e.Message != "" {
			v.LastError = e.Message
		}
	default:
		s.mu.Unlock()
		return
	}
	if !e.At.IsZero() {
		v.At = e.At
	}
	s.smartRuns[node] = v
	s.mu.Unlock()
	s.notify()
}
