package main

import (
	"context"
	"log/slog"
	"reflect"
	"sort"
	"time"

	"github.com/giovi321/panopticon/internal/settings"
	"github.com/giovi321/panopticon/internal/store"
)

// storeWatchEvery is how often the server asks the database whether another
// process, such as the command line, wrote to it.
const storeWatchEvery = time.Second

// followStore re-reads the stored settings when another process changes the
// database, and tells the services whose sections changed, so a change made
// with the command line (panopticon auth mode local) reaches a running server
// within seconds. read returns the stored settings and lists. The refresh
// keeps what the process runs on (settings.Reread), so a restart-class change
// saved from the page stays pending, and runs under the live settings lock, so
// a save from the page is built on the refreshed values.
func followStore(ctx context.Context, db *store.Store, live *settings.Live, read storedReader,
	every time.Duration, log *slog.Logger) {
	last, err := db.DataVersion()
	if err != nil {
		log.Warn("database watch not started", "err", err)
		return
	}
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			v, err := db.DataVersion()
			if err != nil || v == last {
				continue
			}
			last = v
			refreshStored(live, read, log)
		}
	}()
}

// storedReader reads the stored settings rows and list items.
type storedReader func() ([]store.StoredSetting, map[string][]store.ListRow, error)

func refreshStored(live *settings.Live, read storedReader, log *slog.Logger) {
	live.Lock()
	defer live.Unlock()
	rows, lists, err := read()
	if err != nil {
		log.Warn("stored settings not re-read after a change by another process", "err", err)
		return
	}
	next, err := settings.Reread(*live.Get(), rows, lists)
	if err != nil {
		log.Warn("stored settings not re-read after a change by another process", "err", err)
		return
	}
	if secs := changedSections(live.Get(), &next); len(secs) > 0 {
		live.Swap(&next, secs)
	}
}

// changedSections names the sections with a key whose source or value
// differs between two resolutions.
func changedSections(old, next *settings.Effective) []string {
	seen := map[string]bool{}
	for path, n := range next.Values {
		o, ok := old.Values[path]
		if ok && o.Source == n.Source && reflect.DeepEqual(o.Value, n.Value) {
			continue
		}
		if k, ok := settings.Lookup(path); ok {
			seen[k.Section] = true
		}
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
