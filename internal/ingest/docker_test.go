package ingest

import (
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/state"
)

type fakeLists struct{ calls []string }

func (f *fakeLists) Attributes(host string, payload []byte, retained bool) {
	f.calls = append(f.calls, "attr:"+host+":"+string(payload))
}
func (f *fakeLists) Topic(host string, payload []byte, retained bool) {
	f.calls = append(f.calls, "topic:"+host+":"+string(payload))
}

func TestContainerListsAreRouted(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC) }
	f := &fakeLists{}
	s := &ServerStatus{Base: "server-status", Discovery: "homeassistant", State: state.New(now, time.Minute), Now: now, Docker: f}
	s.Handle("server-status/nimbus/docker/docker_containers/attributes", []byte(`{"containers":[]}`), false)
	s.Handle("server-status/nimbus/docker/docker_running/attributes", []byte(`{}`), false)
	s.Handle("server-status/nimbus/panopticon/containers", []byte(`{"v":1}`), true)
	want := []string{`attr:nimbus:{"containers":[]}`, `topic:nimbus:{"v":1}`}
	if len(f.calls) != 2 || f.calls[0] != want[0] || f.calls[1] != want[1] {
		t.Fatalf("calls %v", f.calls)
	}
	// Without a tracker both are ignored as before.
	s.Docker = nil
	s.Handle("server-status/nimbus/panopticon/containers", []byte(`{"v":1}`), true)
}
