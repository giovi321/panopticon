package tracker

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

var (
	listMarker = regexp.MustCompile(`^(?:[-*+]\s+)?(?:\[[ xX]\]\s+)?`)
	datePrefix = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}(?:[ T]\d{1,2}:\d{2})?:?\s+`)
	clockTime  = regexp.MustCompile(`^(\d{1,2}):(\d{2})$`)
	dayDur     = regexp.MustCompile(`^(\d+)d$`)
)

// normalize strips a list marker, a checkbox and a leading date from a line
// the operator wrote, so "- 2026-12-07: snooze 2h" reads as "snooze 2h".
func normalize(line string) string {
	s := strings.TrimSpace(line)
	s = listMarker.ReplaceAllString(s, "")
	s = datePrefix.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

// parseUntil reads the argument of "snooze": a duration (90m, 2h, 1h30m,
// 3d) or a clock time (18:30, the next time the clock shows it in loc).
func parseUntil(arg string, now time.Time, loc *time.Location) (time.Time, error) {
	arg = strings.TrimSpace(strings.TrimPrefix(strings.ToLower(arg), "until "))
	if arg == "" {
		return time.Time{}, fmt.Errorf("snooze needs a duration such as 2h or a time such as 18:30")
	}
	if m := clockTime.FindStringSubmatch(arg); m != nil {
		h, _ := strconv.Atoi(m[1])
		mi, _ := strconv.Atoi(m[2])
		if h > 23 || mi > 59 {
			return time.Time{}, fmt.Errorf("%q is not a time of day", arg)
		}
		l := now.In(loc)
		t := time.Date(l.Year(), l.Month(), l.Day(), h, mi, 0, 0, loc)
		if !t.After(now) {
			t = t.AddDate(0, 0, 1)
		}
		return t.UTC(), nil
	}
	if m := dayDur.FindStringSubmatch(arg); m != nil {
		n, _ := strconv.Atoi(m[1])
		return now.Add(time.Duration(n) * 24 * time.Hour), nil
	}
	d, err := time.ParseDuration(arg)
	if err != nil || d <= 0 {
		return time.Time{}, fmt.Errorf("%q is neither a duration such as 2h nor a time such as 18:30", arg)
	}
	return now.Add(d), nil
}

// Poll reads back every recent tracked note: lines the operator added under
// "## Thread" become decisions or triage requests, each applied once; lines
// Panopticon wrote that are missing (an editor overwrote the file) are
// written again.
func (v *Vault) Poll() error {
	if err := v.Check(); err != nil {
		return err
	}
	v.refreshNames()
	if err := v.maintain(); err != nil {
		return err
	}
	if err := v.rewriteLinkRows(); err != nil {
		v.Log.Warn("vault link rows", "err", err)
	}
	refs, err := v.Store.Notes()
	if err != nil {
		return err
	}
	now := v.Now()
	var errs []error
	for _, r := range refs {
		if r.State == engine.StateResolved && !r.Resolved.IsZero() && now.Sub(r.Resolved) > v.RecentFor {
			continue
		}
		if err := v.readBack(r); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.File, err))
		}
	}
	return errors.Join(errs...)
}

// maintain repairs clashes, then ends the reservations whose number now has a
// file and those that expired. It holds v.mu and then the directory lock, the
// order every writer uses. A repair failure is logged, not returned.
func (v *Vault) maintain() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	unlock, err := v.dirLock()
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := v.repair(); err != nil {
		v.Log.Warn("vault repair", "err", err)
	}
	ns, err := v.numbers()
	if err != nil {
		return err
	}
	_, err = v.Store.EndReservations(ns, v.Now())
	return err
}

func (v *Vault) readBack(r NoteRef) error {
	n, ok, err := v.Store.NoteOf(r.IssueID)
	if err != nil || !ok {
		return err
	}
	path, err := v.locate(&n)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !isOwn(string(raw), &n) {
		return notOwn(&n)
	}
	known, err := v.Store.Lines(n.File)
	if err != nil {
		return err
	}
	ownText := map[string]bool{}
	consumed := map[string]bool{}
	var seq int64
	var own []Line
	for _, l := range known {
		if l.Seq > seq {
			seq = l.Seq
		}
		if l.Own {
			ownText[l.Text] = true
			own = append(own, l)
		} else {
			consumed[l.Key] = true
		}
	}
	thread := ThreadLines(string(raw))
	present := map[string]bool{}
	for _, l := range thread {
		present[l] = true
	}

	// Lines Panopticon wrote that are gone: write them again, in order.
	var lost []string
	for _, l := range own {
		if !present[l.Text] {
			lost = append(lost, l.Text)
		}
	}
	if len(lost) > 0 {
		v.Log.Warn("issue note lost lines, writing them again", "file", n.File, "lines", len(lost))
		if err := v.write(n, lost, nil); err != nil {
			return err
		}
	}

	occur := map[string]int{}
	var replies []string
	var add []Line
	for _, l := range thread {
		if ownLine.MatchString(l) || ownText[l] {
			continue
		}
		norm := normalize(l)
		if norm == "" {
			continue
		}
		occur[norm]++
		key := "in:" + hash(norm) + "#" + strconv.Itoa(occur[norm])
		if consumed[key] {
			continue
		}
		seq++
		add = append(add, Line{Key: key, Own: false, Seq: seq, Text: l})
		if reply := v.apply(r.IssueID, norm); reply != "" {
			replies = append(replies, v.threadLine(v.Now(), reply))
		}
	}
	// Consumed first: a failure to write a reply must not apply a decision twice.
	if err := v.Store.AddLines(n.File, add); err != nil {
		return err
	}
	if len(replies) > 0 {
		return v.write(n, replies, [][2]string{{"updated", v.today()}})
	}
	return nil
}

// apply turns one line into a decision or a triage request. It returns a
// reply for the thread when the line could not be applied; an applied
// decision is answered through its own event ("applied: ...").
func (v *Vault) apply(issueID int64, line string) string {
	lower := strings.ToLower(line)
	word, rest, _ := strings.Cut(lower, " ")
	var err error
	switch {
	case word == "snooze":
		var until time.Time
		if until, err = parseUntil(rest, v.Now(), v.Loc); err == nil {
			_, err = v.Decider.Decide(issueID, "snooze", until, Who)
		}
	case word == "unsnooze" && strings.TrimSpace(rest) == "":
		_, err = v.Decider.Decide(issueID, "unsnooze", time.Time{}, Who)
	case word == "ignore" && strings.TrimSpace(rest) == "":
		_, err = v.Decider.Decide(issueID, "ignore", time.Time{}, Who)
	case strings.Contains(lower, "@agent") || word == "triage":
		err = v.Decider.AddNote(issueID, engine.EvTriageRequested, Who, line)
	default:
		return "" // a remark: nothing to do
	}
	if err != nil {
		return fmt.Sprintf("not applied: %q: %s", line, plainErr(err))
	}
	return ""
}

func plainErr(err error) string {
	s := err.Error()
	for _, p := range []string{"invalid: ", "conflict: ", "not found"} {
		s = strings.TrimPrefix(s, p)
	}
	if errors.Is(err, engine.ErrNotFound) {
		return "the issue no longer exists"
	}
	return s
}
