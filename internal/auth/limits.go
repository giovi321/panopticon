package auth

import (
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/giovi321/panopticon/internal/store"
)

const (
	failWindowLen   = 15 * time.Minute // failures count within this window
	accountMaxFails = 5                // failures in the window that lock an account
	accountLockStep = 15 * time.Minute // first lock, and each further failure adds this
	accountLockCap  = time.Hour        // a lock never reaches further than this from now
	addrMaxFails    = 20               // failures in the window that block an address
	addrBlockFor    = 15 * time.Minute
	limiterMaxKeys  = 10000
)

// addrLimiter blocks a client address after too many failures. It lives in
// memory: a restart forgives, and the map is bounded.
type addrLimiter struct {
	mu sync.Mutex
	m  map[netip.Addr]*addrState
}

type addrState struct {
	fails   []time.Time
	blocked time.Time // blocked until
}

func (l *addrLimiter) init() { l.m = map[netip.Addr]*addrState{} }

// reserve counts one attempt against the address before it is checked, so
// attempts running at the same time cannot all slip under the limit. ok is
// false when the address is blocked or the window already holds the maximum;
// the latter starts the block (started). A good sign-in gives the attempt back
// with refund.
func (l *addrLimiter) reserve(a netip.Addr, now time.Time) (ok, started bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.m) >= limiterMaxKeys {
		for k, s := range l.m {
			if now.After(s.blocked) && (len(s.fails) == 0 || now.Sub(s.fails[len(s.fails)-1]) > failWindowLen) {
				delete(l.m, k)
			}
		}
		for k := range l.m { // still full: make room for the new address
			if len(l.m) < limiterMaxKeys {
				break
			}
			delete(l.m, k)
		}
	}
	s := l.m[a]
	if s == nil {
		s = &addrState{}
		l.m[a] = s
	}
	if now.Before(s.blocked) {
		return false, false
	}
	keep := s.fails[:0]
	for _, t := range s.fails {
		if now.Sub(t) <= failWindowLen {
			keep = append(keep, t)
		}
	}
	s.fails = keep
	if len(s.fails) >= addrMaxFails {
		s.blocked = now.Add(addrBlockFor)
		s.fails = nil
		return false, true
	}
	s.fails = append(s.fails, now)
	return true, false
}

// refund takes back the newest counted attempt of the address.
func (l *addrLimiter) refund(a netip.Addr) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if s := l.m[a]; s != nil && len(s.fails) > 0 {
		s.fails = s.fails[:len(s.fails)-1]
	}
}

// failWindow remembers when each account last failed, so a count in the
// users row that is older than the window starts again at one. After a
// restart the map is empty and the stored count stands.
type failWindow struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (f *failWindow) init() { f.last = map[string]time.Time{} }

// touch records now as the last attempt of name and reports whether the one
// before it is older than the window.
func (f *failWindow) touch(name string, now time.Time) (stale bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name = strings.ToLower(name)
	t, ok := f.last[name]
	stale = ok && now.Sub(t) > failWindowLen
	if len(f.last) >= limiterMaxKeys {
		for k, v := range f.last {
			if now.Sub(v) > failWindowLen {
				delete(f.last, k)
			}
		}
	}
	if len(f.last) < limiterMaxKeys {
		f.last[name] = now
	}
	return stale
}

func (f *failWindow) clear(name string) {
	f.mu.Lock()
	delete(f.last, strings.ToLower(name))
	f.mu.Unlock()
}

// locked reports whether the account is locked at now.
func locked(u store.User, now time.Time) bool { return now.Before(u.LockedUntil) }

// reserveAccount counts one attempt against the account before the password
// is checked, from a fresh read of the row under a lock, so attempts running
// at the same time cannot share one stale count. The fifth attempt in the
// window proceeds but sets the lock at once, so every attempt after it is
// refused even if it carries the right password; each attempt while locked
// adds 15 minutes, up to one hour from now. It returns the row, whether the
// attempt is refused (locked), and whether this attempt set the lock.
func (a *Authenticator) reserveAccount(id int64, name string, now time.Time) (u store.User, refused, justLocked bool, err error) {
	a.acctMu.Lock()
	defer a.acctMu.Unlock()
	u, found, err := a.store.UserByName(name)
	if err != nil || !found {
		return u, true, false, err
	}
	count := u.FailedCount
	if a.fails.touch(u.Username, now) {
		count = 0
	}
	count++
	patch := store.UserPatch{FailedCount: &count}
	until := u.LockedUntil
	refused = now.Before(until)
	if refused || count >= accountMaxFails {
		base := now
		if until.After(now) {
			base = until
		}
		until = base.Add(accountLockStep)
		if lim := now.Add(accountLockCap); until.After(lim) {
			until = lim
		}
		patch.LockedUntil = &until
		justLocked = !refused && count == accountMaxFails
	}
	if err := a.store.UpdateUser(u.ID, patch); err != nil {
		return u, true, false, err
	}
	return u, refused, justLocked, nil
}

// clearAccountFailures resets the count and the lock after a good sign-in.
func (a *Authenticator) clearAccountFailures(u store.User) error {
	a.acctMu.Lock()
	defer a.acctMu.Unlock()
	a.fails.clear(u.Username)
	zero, none := 0, time.Time{}
	return a.store.UpdateUser(u.ID, store.UserPatch{FailedCount: &zero, LockedUntil: &none})
}
