package channels

import "testing"

func TestWakeSignalsEveryWorker(t *testing.T) {
	o := &Outbox{}
	o.cur.Store(&specSet{wake: map[string]chan struct{}{"a": make(chan struct{}, 1), "b": make(chan struct{}, 1)}})
	o.Wake()
	o.Wake() // a second wake does not block
	for id, ch := range o.cur.Load().wake {
		if len(ch) != 1 {
			t.Errorf("channel %s: %d wake signals, want 1", id, len(ch))
		}
	}
}
