package checks

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/giovi321/panopticon/internal/state"
	"github.com/giovi321/panopticon/internal/store"
)

// Issues resolves the issues of a paused check; *engine.Engine implements it.
type Issues interface {
	ResolveItems(node, prefix, who, note, reason string, forget func()) ([]int64, error)
}

const (
	maxPause     = 366 * day
	maxPauseNote = 500 // characters
)

// Pause stops a check until until, or until resumed when it is zero. A check
// that is already paused gets the new end and note. The open issues of its
// items are resolved and the items leave the state. who is who asked, source
// where from: "web", "mcp" or "triage".
func (s *Service) Pause(ref string, until time.Time, note, who, source string) (store.CheckPause, error) {
	s.pauseMu.Lock()
	defer s.pauseMu.Unlock()
	now := s.Now().UTC()
	note = strings.TrimSpace(note)
	if !until.IsZero() {
		if !until.After(now) || until.After(now.Add(maxPause)) {
			return store.CheckPause{}, fmt.Errorf("%w: until must be in the future and at most 366 days ahead", ErrInvalid)
		}
		until = until.UTC()
	}
	if utf8.RuneCountInString(note) > maxPauseNote {
		return store.CheckPause{}, fmt.Errorf("%w: note is longer than %d characters", ErrInvalid, maxPauseNote)
	}
	c, err := s.find(ref)
	if err != nil {
		return store.CheckPause{}, err
	}
	node, id := c.Spec.Node, c.Spec.ID
	p := store.CheckPause{Node: node, Check: id, Until: until, Note: note, SetBy: who, Source: source, SetAt: now}
	if err := s.Store.PutCheckPause(p); err != nil {
		return store.CheckPause{}, err
	}

	// The pause is stored from here on: every step runs, whatever fails.
	recorded := s.record(node, id, "paused", now)
	// The scheduler first, so it writes no item again once they are gone.
	pushed := s.pushPaused()
	resolved := s.resolve(node, id, who)

	text := "paused until resumed"
	if !until.IsZero() {
		text = "paused until " + until.Format(time.RFC3339)
	}
	if note != "" {
		text += ": " + note
	}
	s.audit(ref, who, source, text)
	return p, errors.Join(recorded, pushed, resolved)
}

// Resume ends the pause of a check; ErrNotFound when it is not paused.
func (s *Service) Resume(ref, who, source string) error {
	s.pauseMu.Lock()
	defer s.pauseMu.Unlock()
	node, id, _ := strings.Cut(ref, "/")
	had, err := s.Store.DeleteCheckPause(node, id)
	if err != nil {
		return err
	}
	if !had {
		return ErrNotFound
	}
	err = errors.Join(s.record(node, id, "resumed", s.Now()), s.pushPaused())
	s.audit(ref, who, source, "resumed")
	return err
}

// LoadPauses gives the source the stored pauses, at the start.
func (s *Service) LoadPauses() error {
	s.pauseMu.Lock()
	defer s.pauseMu.Unlock()
	return s.pushPaused()
}

// Tick ends the pauses whose time is up and drops those of checks that are
// gone from the config and the map. For the pauses that stay it resolves again:
// a scheduler tick under way at the pause can write the check's items once
// more, and an issue can open on them.
func (s *Service) Tick(now time.Time) {
	s.pauseMu.Lock()
	defer s.pauseMu.Unlock()
	pauses, err := s.Store.CheckPauses()
	if err != nil {
		slog.Error("read check pauses", "err", err)
		return
	}
	// nil: the source has not listed its checks yet, so none counts as gone.
	checks := s.Source.Checks()
	known := map[string]bool{}
	for _, c := range checks {
		known[c.Spec.Ref()] = true
	}
	changed := false
	for _, p := range pauses {
		gone := checks != nil && !known[p.Node+"/"+p.Check]
		expired := !p.Until.IsZero() && !now.Before(p.Until)
		if !gone && !expired {
			if err := s.resolve(p.Node, p.Check, p.SetBy); err != nil {
				slog.Error("resolve paused check", "node", p.Node, "check", p.Check, "err", err)
			}
			continue
		}
		if _, err := s.Store.DeleteCheckPause(p.Node, p.Check); err != nil {
			slog.Error("end check pause", "node", p.Node, "check", p.Check, "err", err)
			continue
		}
		changed = true
		if !gone {
			if err := s.record(p.Node, p.Check, "resumed", now); err != nil {
				slog.Error("record resume", "node", p.Node, "check", p.Check, "err", err)
			}
		}
	}
	if changed {
		if err := s.pushPaused(); err != nil {
			slog.Error("resume checks", "err", err)
		}
	}
}

// pushPaused gives the source the stored set of paused checks.
func (s *Service) pushPaused() error {
	pauses, err := s.Store.CheckPauses()
	if err != nil {
		return err
	}
	refs := map[string]bool{}
	for _, p := range pauses {
		refs[p.Node+"/"+p.Check] = true
	}
	s.Source.SetPaused(refs)
	return nil
}

func (s *Service) record(node, id, st string, at time.Time) error {
	return s.Store.AppendCheckResults(nil, []store.CheckChange{{Node: node, Check: id, At: at.UTC(), State: st}})
}

// resolve resolves the issues of the check's items and removes the items under
// the engine's lock, so no evaluation sees them in between.
func (s *Service) resolve(node, id, who string) error {
	prefix := "probe/" + id + "/"
	forget := func() {
		for _, it := range s.State.Items(node) {
			if it.Source == state.SourceProbe && strings.HasPrefix(it.Key, prefix) {
				s.State.ForgetItem(node, it.Key)
			}
		}
	}
	if s.Issues == nil {
		forget()
		return nil
	}
	_, err := s.Issues.ResolveItems(node, prefix, who, "Check paused by "+who, "check paused", forget)
	return err
}

// audit writes the settings-audit row of a pause or resume. The change has
// happened by then, so a failure is only logged.
func (s *Service) audit(ref, who, source, note string) {
	if s.Audit == nil {
		return
	}
	// The settings audit knows "ui" for the web UI and "api" for the rest.
	via := "api"
	if source == "web" {
		via = "ui"
	}
	if err := s.Audit("probes.checks/"+ref, who, via, note); err != nil {
		slog.Error("audit check pause", "check", ref, "err", err)
	}
}
