package channels

import (
	"fmt"
	"strings"
)

// SkippedChannelsError says which listed channels a gate notice skipped
// because they do not exist, cannot take notices (vault) or were all
// disabled. The notice still went to the other channels or the paging ones.
type SkippedChannelsError struct{ IDs []string }

func (e *SkippedChannelsError) Error() string {
	return fmt.Sprintf("channels skipped: %s", strings.Join(e.IDs, ", "))
}

// GateNotice queues a notice of the notification gate (summary or alarm)
// with its JSON data to the listed channels, or to the paging channels when
// the list is empty. A listed channel that does not exist or is a vault
// channel is skipped and named in a *SkippedChannelsError, returned after the
// rest were queued; when no listed channel is left, or every one left is
// disabled (then named too), the paging channels get it. A disabled channel
// among enabled ones is skipped silently. A node hold or a maintenance
// window does not hold it: it is about the gate, not a node. ref keeps the
// notice from being queued twice on a channel.
func (o *Outbox) GateNotice(to []string, kind, title, body, ref, data string) error {
	ss := o.cur.Load()
	var ids, skipped []string
	for _, id := range to {
		if s := ss.byID[id]; s == nil || s.Type == "vault" {
			skipped = append(skipped, id)
			continue
		}
		ids = append(ids, id)
	}
	pick := func(ids []string) []NewNotice {
		var ns []NewNotice
		seen := map[string]bool{}
		for _, id := range ids {
			if s := ss.byID[id]; s == nil || !s.Enabled || seen[id] {
				continue
			}
			seen[id] = true
			ns = append(ns, NewNotice{Channel: id, Kind: kind, Title: title, Body: body, Ref: ref, Data: data})
		}
		return ns
	}
	var ns []NewNotice
	if len(ids) > 0 {
		if ns = pick(ids); len(ns) == 0 {
			// Every listed channel is disabled: never a silent drop.
			skipped = append(skipped, ids...)
		}
	}
	if len(ns) == 0 {
		ns = pick(o.Paging())
	}
	if len(ns) > 0 {
		if err := o.store.InsertNotices(ns, o.now()); err != nil {
			return err
		}
		o.wakeAll()
	}
	if len(skipped) > 0 {
		return &SkippedChannelsError{IDs: skipped}
	}
	return nil
}
