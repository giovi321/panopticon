package tracker

import (
	"fmt"
	"os"
	"strings"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
)

// Planned is a note the first start would backfill.
type Planned struct {
	Local  string // L<id>
	Title  string // the note's title, with the vault's host name
	Number int
}

// Plan is what the first start of this version does in the vault.
type Plan struct {
	Clashes []Clash   // NewNumber filled in order
	Create  []Planned // backfill, in local id order, numbers after the clashes
	Links   []string  // own note files whose link row would change
}

// issueReader is what the engine offers beyond Decider, for the titles.
type issueReader interface {
	Issue(id int64) (engine.Issue, error)
}

// reopenNoteThere reports whether the note a reopen would append to exists,
// as track finds it: recorded in the store and locatable in the folder.
func (v *Vault) reopenNoteThere(id int64) bool {
	prev, ok, err := v.Store.NoteOf(id)
	if err != nil || !ok {
		return false
	}
	_, err = v.locate(&prev)
	return err == nil
}

// Plan lists the renumberings, the backfilled notes and the link rows the
// first poll would write, for the tracks the outbox would start. It writes
// nothing to the vault folder and takes no directory lock (the lock is a file
// in the folder). The only store write is the one locate makes to follow a
// moved note, which the command accepts because it runs on a copy of the
// database. Adopting a leftover of an interrupted renumber (adoptable) is not
// modelled: the plan counts such a note as a plain clash.
// Numbers are handed out without storing reservations: the clashes
// first, in number order, then the creates, each one past the folder, the
// live reservations and the numbers planned before it.
func (v *Vault) Plan(tracks []channels.Track) (Plan, error) {
	var p Plan
	cl, err := v.clashes()
	if err != nil {
		return p, err
	}
	last := 0
	for _, c := range cl {
		n, err := v.nextNumber(last)
		if err != nil {
			return p, err
		}
		c.NewNumber = n
		last = n
		p.Clashes = append(p.Clashes, c)
	}
	rd, _ := v.Decider.(issueReader)
	for _, t := range tracks {
		if _, ok, err := v.Store.NoteOf(t.IssueID); err != nil {
			return p, err
		} else if ok {
			continue // the issue has its note: the run appends to it
		}
		if t.ReopenOf != 0 && v.reopenNoteThere(t.ReopenOf) {
			continue // appends to the existing note; without it the run creates one
		}
		n, err := v.nextNumber(last)
		if err != nil {
			return p, err
		}
		last = n
		pl := Planned{Local: engine.LocalRef(t.IssueID), Number: n}
		if rd != nil {
			if is, err := rd.Issue(t.IssueID); err == nil {
				pl.Title = v.noteTitle(is)
			}
		}
		p.Create = append(p.Create, pl)
	}
	p.Links, err = v.planLinks()
	return p, err
}

// noteTitle is the title create gives the note of an issue.
func (v *Vault) noteTitle(is engine.Issue) string {
	ref := is.Root
	if ref == "" {
		ref = is.Node
	}
	host := v.Display(ref)
	title := titleFor(is.Title, ref, host)
	if !strings.HasPrefix(strings.ToLower(title), strings.ToLower(host)) {
		title = host + " " + title
	}
	return title
}

// planLinks lists the files rewriteLinkRows would change. Nothing once the
// rewrite is recorded as done.
func (v *Vault) planLinks() ([]string, error) {
	if done, err := v.Store.MetaDone(LinkRowsKey); err != nil || done {
		return nil, err
	}
	notes, err := v.Store.OwnNotes()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, n := range notes {
		path, err := v.locate(&n)
		if err != nil {
			continue // gone: the rewrite skips it as well
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		note := string(raw)
		if frontmatterValue(note, "panopticon") != fmt.Sprint(n.First) {
			continue
		}
		lines, _ := splitLines(note)
		for _, l := range lines {
			if strings.HasPrefix(l, "|Panopticon|") {
				if l != linkRow(v.PublicURL, n.Number) {
					out = append(out, n.File) // locate may have followed a rename
				}
				break
			}
		}
	}
	return out, nil
}
