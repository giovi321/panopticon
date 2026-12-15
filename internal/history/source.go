package history

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Source names, as written in history.sources and in rule test answers.
// history.sources names integration instances by id, or own; the type names
// SourceHA and SourceO2 are kept for older files and mean every enabled
// instance of that type that serves history.
const (
	SourceHA   = "home_assistant"
	SourceO2   = "openobserve"
	SourceOwn  = "own"
	SourceNone = "none"
)

// Labeler is a source with a name for people of its own (an integration
// instance: its name and id).
type Labeler interface {
	Label() string
}

// SourceLabel is a source's name for people: its own label, else Label of
// its name.
func SourceLabel(s Source) string {
	if l, ok := s.(Labeler); ok {
		if v := l.Label(); v != "" {
			return v
		}
	}
	return Label(s.Name())
}

// Label is the name for people of a source name that has no source at
// hand: the type names and own, else the name itself.
func Label(name string) string {
	switch name {
	case SourceHA:
		return "Home Assistant"
	case SourceO2:
		return "OpenObserve"
	case SourceOwn:
		return "own history"
	}
	return name
}

// Point is one value of a series. Num nil means no numeric value.
type Point struct {
	At  time.Time
	Num *float64
}

// Series is the history of one item over the requested span.
type Series struct {
	Item   string
	Source string
	// Ref names what the source read: the Home Assistant entity id, or the
	// OpenObserve query.
	Ref string
	// Note says why earlier sources were passed over, or why there is
	// nothing.
	Note   string
	Points []Point
	// Hold is how long after a point the item still counts as reporting.
	// Zero means until the next point: Home Assistant records changes only,
	// so a value holds until it changes. The own history writes an unchanged
	// value at least every sample interval and OpenObserve answers once per
	// step, so a longer silence there means the item stopped reporting.
	Hold time.Duration
}

// ItemRef names an item for the sources.
type ItemRef struct {
	ID   string // node/key
	Node string
	Key  string
}

// Source is one place history can come from.
type Source interface {
	Name() string
	// Fetch returns the series of the items the source covers, keyed by
	// item id, and for items it does not cover a short reason. An error
	// means the source could not be read at all.
	Fetch(ctx context.Context, items []ItemRef, from, to time.Time) (map[string]Series, map[string]string, error)
}

// Fetcher asks the sources in order; per item the first source that is
// reachable and covers it wins.
type Fetcher struct {
	// Sources is the initial order; SetSources replaces it while requests
	// run. Do not write the field after the fetcher is shared.
	Sources []Source

	mu  sync.RWMutex
	set bool
	cur []Source
}

// SetSources replaces the sources, in the order they are asked. Requests that
// run meanwhile use the old or the new list, never a mix.
func (f *Fetcher) SetSources(s []Source) {
	f.mu.Lock()
	f.cur, f.set = append([]Source(nil), s...), true
	f.mu.Unlock()
}

func (f *Fetcher) sources() []Source {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.set {
		return f.cur
	}
	return f.Sources
}

// Availabler is a source whose coverage changes at run time (the Home
// Assistant group, whose integration instances come and go). A source
// that is not available is neither listed nor asked.
type Availabler interface {
	Available() bool
}

func usable(s Source) bool {
	a, ok := s.(Availabler)
	return !ok || a.Available()
}

// Configured lists the names of the available sources, in order.
func (f *Fetcher) Configured() []string {
	all := f.sources()
	out := make([]string, 0, len(all))
	for _, s := range all {
		if usable(s) {
			out = append(out, s.Name())
		}
	}
	return out
}

// Label is the name for people of the source called name: its own label
// when the fetcher has it, else Label(name).
func (f *Fetcher) Label(name string) string {
	for _, s := range f.sources() {
		if s.Name() == name {
			return SourceLabel(s)
		}
	}
	return Label(name)
}

// Labels maps the name of every source the fetcher holds, available or
// not, to its name for people.
func (f *Fetcher) Labels() map[string]string {
	out := map[string]string{}
	for _, s := range f.sources() {
		out[s.Name()] = SourceLabel(s)
	}
	return out
}

// Has reports whether a source of that name is configured and available.
func (f *Fetcher) Has(name string) bool {
	for _, s := range f.sources() {
		if s.Name() == name && usable(s) {
			return true
		}
	}
	return false
}

// Fetch returns one series per item, in the order given, and notes for the
// whole request (a source that could not be read). only, when set, limits
// the request to that one source.
func (f *Fetcher) Fetch(ctx context.Context, items []ItemRef, from, to time.Time, only string) ([]Series, []string) {
	var notes []string
	out := make([]Series, len(items))
	done := make([]bool, len(items))
	why := make([][]string, len(items))
	for _, src := range f.sources() {
		if (only != "" && src.Name() != only) || !usable(src) {
			continue
		}
		var left []ItemRef
		for i, it := range items {
			if !done[i] {
				left = append(left, it)
			}
		}
		if len(left) == 0 {
			break
		}
		got, reasons, err := src.Fetch(ctx, left, from, to)
		if err != nil {
			label := SourceLabel(src)
			notes = append(notes, fmt.Sprintf("%s could not be read: %s", label, err.Error()))
			for i := range items {
				if !done[i] {
					why[i] = append(why[i], label+" could not be read")
				}
			}
			continue
		}
		for i, it := range items {
			if done[i] {
				continue
			}
			if s, ok := got[it.ID]; ok && len(s.Points) > 0 {
				s.Item, s.Source = it.ID, src.Name()
				s.Note = strings.Join(why[i], "; ")
				out[i], done[i] = s, true
				continue
			}
			r := reasons[it.ID]
			if r == "" {
				r = "has nothing for this item"
			}
			why[i] = append(why[i], SourceLabel(src)+" "+r)
		}
	}
	for i, it := range items {
		if done[i] {
			continue
		}
		note := strings.Join(why[i], "; ")
		if note == "" {
			note = "no history source is configured"
			if only != "" {
				note = f.Label(only) + " is not configured"
			}
		}
		out[i] = Series{Item: it.ID, Source: SourceNone, Note: capitalize(note)}
	}
	return out, notes
}

func capitalize(s string) string {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return s
	}
	return string(s[0]-'a'+'A') + s[1:]
}

// Group is one named source served by several parts, asked in order: per
// item the first part that covers it wins. A type name in history.sources
// (home_assistant, openobserve) is a group of the enabled integration
// instances of that type, and in legacy mode the source of the old history
// settings after them. Parts is called per request, so instances added or
// removed in Settings count at once.
type Group struct {
	SourceName string
	// Title is the group's name for people; Label(SourceName) when empty.
	Title string
	Parts func() []Source
}

// Name is the group's name in history.sources.
func (g *Group) Name() string { return g.SourceName }

// Label is the group's name for people.
func (g *Group) Label() string {
	if g.Title != "" {
		return g.Title
	}
	return Label(g.SourceName)
}

// Available reports whether any part serves the group now.
func (g *Group) Available() bool { return len(g.Parts()) > 0 }

// Fetch asks the parts in order. It fails only when every part failed.
func (g *Group) Fetch(ctx context.Context, items []ItemRef, from, to time.Time) (map[string]Series, map[string]string, error) {
	out := map[string]Series{}
	reasons := map[string]string{}
	var firstErr error
	failed, asked := 0, 0
	left := items
	for _, p := range g.Parts() {
		if len(left) == 0 {
			break
		}
		asked++
		got, why, err := p.Fetch(ctx, left, from, to)
		if err != nil {
			failed++
			if firstErr == nil {
				firstErr = err
			}
			for _, it := range left {
				if reasons[it.ID] == "" {
					reasons[it.ID] = "could not be read: " + err.Error()
				}
			}
			continue
		}
		var next []ItemRef
		for _, it := range left {
			if s, ok := got[it.ID]; ok && len(s.Points) > 0 {
				out[it.ID] = s
				delete(reasons, it.ID)
				continue
			}
			if r := why[it.ID]; r != "" && (reasons[it.ID] == "" || strings.HasPrefix(reasons[it.ID], "could not be read")) {
				reasons[it.ID] = r
			}
			next = append(next, it)
		}
		left = next
	}
	if asked > 0 && failed == asked {
		return nil, nil, firstErr
	}
	return out, reasons, nil
}
