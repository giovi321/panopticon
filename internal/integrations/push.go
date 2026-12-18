package integrations

import (
	"fmt"
	"sort"
	"time"
)

// ErrForbidden marks a push with a token that belongs to another instance.
var ErrForbidden = fmt.Errorf("forbidden")

// Pusher is implemented by the instance of a type that accepts pushes from
// an out-of-process integration (the push type).
type Pusher interface {
	// Sender is the name of the ingest sender whose bearer token may push
	// to this instance.
	Sender() string
	// Push validates and applies one payload through the sink. A payload
	// that is refused changes nothing and returns an error wrapping
	// ErrInvalid.
	Push(body []byte, sink Sink, now time.Time) (PushResult, error)
}

// PushResult is what a push did.
type PushResult struct {
	Nodes int `json:"nodes"`
	Links int `json:"links"`
	Items int `json:"items"`
	// Complete says the payload was a full snapshot and objects it did not
	// list are gone.
	Complete bool `json:"complete,omitempty"`
	// Waiting lists ext ids the payload used that are not bound to a node
	// yet (in the inbox, or ignored): their items and links were dropped.
	Waiting []string `json:"waiting,omitempty"`
	// Refs are the ext ids items and links referred to; the manager turns
	// them into Waiting.
	Refs []string `json:"-"`
}

// Push applies a payload from the ingest sender sender to the push
// instance id.
func (m *Manager) Push(id, sender string, body []byte) (res PushResult, err error) {
	r, gerr := m.get(id)
	if gerr != nil {
		return PushResult{}, gerr
	}
	at := m.clock.Now()
	// Every push to an existing instance leaves a receipt, accepted or not.
	defer func() { m.recordReceipt(id, sender, body, nil, at, res, err) }()
	r.mu.Lock()
	inst, enabled, known := r.inst, r.rec.Enabled, r.known
	r.mu.Unlock()
	if !known || r.typ.Manifest().Mode != ModePush {
		return PushResult{}, fmt.Errorf("%w: %s is not an instance that accepts pushes", ErrInvalid, id)
	}
	pu, ok := inst.(Pusher)
	if !enabled || !ok {
		return PushResult{}, fmt.Errorf("%w: %s is disabled or has no valid configuration", ErrConflict, id)
	}
	if sender == "" || sender != pu.Sender() {
		return PushResult{}, fmt.Errorf("%w: the token belongs to sender %q, not the one this instance accepts", ErrForbidden, sender)
	}
	res, err = pu.Push(body, r.sink, at)
	if err != nil {
		return PushResult{}, err
	}
	seen := map[string]bool{}
	r.sink.mu.Lock()
	for _, ext := range res.Refs {
		if seen[ext] {
			continue
		}
		seen[ext] = true
		if _, ok := r.sink.nodeOf(ext); !ok {
			res.Waiting = append(res.Waiting, ext)
		}
	}
	r.sink.mu.Unlock()
	sort.Strings(res.Waiting)
	m.notify()
	return res, nil
}
