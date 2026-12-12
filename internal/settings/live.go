package settings

import (
	"sync"
	"sync/atomic"
)

// Live holds the effective settings the services read. Get returns the
// current one without locking; Swap replaces it and tells the subscribers of
// the changed sections.
type Live struct {
	cur atomic.Pointer[Effective]
	mu  sync.Mutex
	sub map[string][]chan struct{}

	save sync.Mutex
}

// Lock takes the save lock. A save reads the current settings, builds the
// candidate, writes the stored rows and swaps; holding the lock for all four
// steps keeps two concurrent saves from losing one another's change. Get and
// Swap do not take it.
func (l *Live) Lock() { l.save.Lock() }

// Unlock releases the save lock.
func (l *Live) Unlock() { l.save.Unlock() }

// NewLive starts with e.
func NewLive(e *Effective) *Live {
	l := &Live{sub: map[string][]chan struct{}{}}
	l.cur.Store(e)
	return l
}

// Get returns the current settings. The value is never changed after it is
// published; do not modify it.
func (l *Live) Get() *Effective { return l.cur.Load() }

// Swap publishes e and notifies the subscribers of each changed section. A
// notice is a signal that something changed: notices that arrive before the
// subscriber reads merge into one, and Swap never waits for a subscriber.
func (l *Live) Swap(e *Effective, changedSections []string) {
	l.cur.Store(e)
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range changedSections {
		for _, ch := range l.sub[s] {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
}

// Subscribe returns a channel that receives a value after each Swap that
// names section. Read the new settings with Get.
func (l *Live) Subscribe(section string) <-chan struct{} {
	ch := make(chan struct{}, 1)
	l.mu.Lock()
	l.sub[section] = append(l.sub[section], ch)
	l.mu.Unlock()
	return ch
}
