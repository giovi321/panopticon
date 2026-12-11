package tracker

import "fmt"

// Reserve holds the next free issue number for actor, so a note written
// outside Panopticon does not clash with one it creates. seen is the highest
// number in the caller's own copy of the folder; the number handed out is
// above it. The number is held for ReserveFor or until a file with it
// appears in the folder (the read-back poll ends it).
func (v *Vault) Reserve(actor string, seen int) (Reservation, error) {
	if seen < 0 || seen > MaxSeen {
		return Reservation{}, fmt.Errorf("seen must be between 0 and %d", MaxSeen)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	unlock, err := v.dirLock()
	if err != nil {
		return Reservation{}, err
	}
	defer unlock()
	n, err := v.nextNumber(seen)
	if err != nil {
		return Reservation{}, err
	}
	now := v.Now().UTC()
	r := Reservation{Number: n, Actor: actor, ReservedAt: now, ExpiresAt: now.Add(ReserveFor)}
	if err := v.Store.Reserve(r); err != nil {
		return Reservation{}, fmt.Errorf("reserving %d: %w", n, err)
	}
	return r, nil
}
