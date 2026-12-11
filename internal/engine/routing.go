package engine

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"time"
)

// EvTriageRequested records a request for triage, for example an @agent line
// in the vault issue note or "Ask the agent" in the UI.
const EvTriageRequested = "triage_requested"

// EvNoted records that the vault gave the issue a note number. It is never
// sent to a paging channel; MQTT gets it so the retained state carries the number.
const EvNoted = "noted"

// Track values: which issues get a vault issue note.
const (
	TrackAlways  = "always"
	TrackLasting = "lasting"
	TrackNever   = "never"
)

// RouteKinds are the event kinds a rule can route.
var RouteKinds = []string{EvRaised, EvWorse, EvBetter, EvReminder, EvDecision, EvRecovered, EvClosed,
	EvComment, EvFolded, EvUnfolded, EvTriageRequested, EvTriageStarted, EvAgentNote, EvTriageFailed}

var channelID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Routes maps an event kind to the channel ids it goes to. Decoding replaces
// the whole map, so a PATCH with routes sets them rather than merging.
type Routes map[string][]string

func (r *Routes) UnmarshalJSON(b []byte) error {
	var m map[string][]string
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	*r = m
	return nil
}

// ChannelIDs lists every channel id the routes name.
func (r Routes) ChannelIDs() []string {
	seen := map[string]bool{}
	var out []string
	for _, ids := range r {
		for _, id := range ids {
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	sort.Strings(out)
	return out
}

func (r *Rule) normalizeRouting() error {
	if r.Track == "" {
		r.Track = TrackLasting
	}
	switch r.Track {
	case TrackAlways, TrackLasting, TrackNever:
	default:
		return fmt.Errorf("track %q: must be %s, %s or %s", r.Track, TrackAlways, TrackLasting, TrackNever)
	}
	if len(r.Routes) == 0 {
		r.Routes = nil
		return nil
	}
	valid := map[string]bool{}
	for _, k := range RouteKinds {
		valid[k] = true
	}
	out := Routes{}
	for kind, ids := range r.Routes {
		if !valid[kind] {
			return fmt.Errorf("routes: kind %q: must be one of %v", kind, RouteKinds)
		}
		seen := map[string]bool{}
		list := []string{}
		for _, id := range ids {
			if !channelID.MatchString(id) {
				return fmt.Errorf("routes.%s: channel id %q: lowercase letters, digits, - and _", kind, id)
			}
			if !seen[id] {
				seen[id] = true
				list = append(list, id)
			}
		}
		out[kind] = list
	}
	r.Routes = out
	return nil
}

// AddNote adds an event to an issue, open or resolved, and tells the
// subscribers. Used for read-back from the vault (triage requests) and for
// the triage results.
func (e *Engine) AddNote(id int64, kind, who, text string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok, err := e.repo.Issue(id); err != nil {
		return err
	} else if !ok {
		return ErrNotFound
	}
	if err := e.repo.AddEvent(id, Event{At: e.now(), Kind: kind, Who: who, Text: text}); err != nil {
		return err
	}
	e.notifyLocked()
	return nil
}

// Now is the engine's clock.
func (e *Engine) Now() time.Time { return e.now() }
