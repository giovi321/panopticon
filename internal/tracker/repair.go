package tracker

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/giovi321/panopticon/internal/engine"
)

// Clash is a vault number held by one of Panopticon's notes and by files
// Panopticon did not create.
type Clash struct {
	Number    int
	Own       string   // Panopticon's file
	Others    []string // files it did not create
	NewNumber int      // 0 in a plan that did not allocate
	note      Note
}

var h1Number = regexp.MustCompile(`^# #(\d+)( |$)`)

// clashes lists the clashes between Panopticon's notes and other files, by
// number. It writes nothing to the vault.
func (v *Vault) clashes() ([]Clash, error) {
	notes, err := v.Store.OwnNotes()
	if err != nil {
		return nil, err
	}
	// Own files: the notes whose frontmatter names the note's first issue.
	own := map[string]Note{}
	firsts := map[string]bool{}
	for _, n := range notes {
		firsts[strconv.FormatInt(n.First, 10)] = true
		path, err := v.locate(&n)
		if err != nil {
			continue // gone: nothing to renumber
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if frontmatterValue(string(raw), "panopticon") != strconv.FormatInt(n.First, 10) {
			continue
		}
		own[n.File] = n
	}
	ents, err := os.ReadDir(v.Dir)
	if err != nil {
		return nil, err
	}
	byNumber := map[int][]string{}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		if m := leadingNumber.FindStringSubmatch(e.Name()); m != nil {
			if k, err := strconv.Atoi(m[1]); err == nil {
				byNumber[k] = append(byNumber[k], e.Name())
			}
		}
	}
	var out []Clash
	for num, files := range byNumber {
		var ownFiles, others []string
		for _, f := range files {
			if _, ok := own[f]; ok {
				ownFiles = append(ownFiles, f)
				continue
			}
			// A copy of one of Panopticon's notes (same panopticon: key) is not
			// another writer's file.
			if raw, err := os.ReadFile(filepath.Join(v.Dir, f)); err == nil && firsts[frontmatterValue(string(raw), "panopticon")] {
				continue
			}
			others = append(others, f)
		}
		if len(ownFiles) == 0 || len(others) == 0 {
			continue
		}
		sort.Strings(ownFiles)
		sort.Strings(others)
		// Two own notes never clash; if one does share a number with a
		// foreign file, each is renumbered in turn.
		for _, f := range ownFiles {
			out = append(out, Clash{Number: num, Own: f, Others: others, note: own[f]})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Number != out[j].Number {
			return out[i].Number < out[j].Number
		}
		return out[i].Own < out[j].Own
	})
	return out, nil
}

// repair renumbers each of Panopticon's notes that shares its number with
// another writer's file, in number order. The caller holds v.mu and the
// directory lock. A failure on one clash is logged and the others still run.
func (v *Vault) repair() ([]Clash, error) {
	cl, err := v.clashes()
	if err != nil {
		return nil, err
	}
	var done []Clash
	for _, c := range cl {
		if err := v.renumber(&c); err != nil {
			v.Log.Warn("issue note renumbering failed", "file", c.Own, "number", c.Number, "err", err)
			continue
		}
		done = append(done, c)
	}
	return done, nil
}

func (v *Vault) renumber(c *Clash) error {
	m := leadingNumber.FindStringSubmatch(c.Own)
	if m == nil {
		return fmt.Errorf("%s has no leading number", c.Own)
	}
	rest := strings.TrimPrefix(c.Own, m[1])
	oldPath := filepath.Join(v.Dir, c.Own)
	text := fmt.Sprintf("renumbered from #%d: the number is taken by %s", c.Number, c.Others[0])
	tl := v.threadLine(v.Now(), text)

	if !v.stillOwn(oldPath, c.note.First) {
		return fmt.Errorf("%s is no longer a note Panopticon created", c.Own)
	}
	newName, n, adoptedLine, adopted, err := v.adoptable(c)
	if err != nil {
		return err
	}
	if !adopted {
		if n, err = v.nextNumber(0); err != nil {
			return err
		}
		newName = strconv.Itoa(n) + rest
		newPath := filepath.Join(v.Dir, newName)
		if _, err := os.Stat(newPath); err == nil {
			return fmt.Errorf("%s exists", newName)
		}
		raw, err := os.ReadFile(oldPath)
		if err != nil {
			return err
		}
		note := string(raw)
		lines, nl := splitLines(note)
		for i, l := range lines {
			if g := h1Number.FindStringSubmatch(l); g != nil {
				if k, _ := strconv.Atoi(g[1]); k == c.Number {
					lines[i] = fmt.Sprintf("# #%d", n) + strings.TrimPrefix(l, "# #"+g[1])
				}
				break
			}
		}
		for i, l := range lines {
			if strings.HasPrefix(l, "|Panopticon|") {
				lines[i] = linkRow(v.PublicURL, n)
				break
			}
		}
		note = strings.Join(lines, nl)
		note = setFrontmatter(note, [][2]string{{"id", strconv.Itoa(n)}, {"updated", v.today()}})
		note, _ = appendToThread(note, []string{tl})
		if err := writeAtomic(newPath, []byte(note)); err != nil {
			return err
		}
	}
	// The store first: if it fails the old note stays and the new file goes.
	if err := v.Store.Renumber(c.Own, newName, n); err != nil {
		if !adopted {
			os.Remove(filepath.Join(v.Dir, newName))
		}
		return err
	}
	c.NewNumber = n
	var errs []error
	if !v.stillOwn(oldPath, c.note.First) {
		// Someone replaced the file meanwhile: it is not ours to remove.
		v.Log.Warn("old issue note replaced, not removed", "file", c.Own)
	} else if err := os.Remove(oldPath); err != nil {
		// The store points at the new file; the old one is a copy now and is
		// not a clash, so the next poll does not renumber again.
		v.Log.Warn("old issue note not removed", "file", c.Own, "err", err)
	}
	if adopted {
		tl = adoptedLine // record the line the file holds
	}
	errs = append(errs, v.recordOwn(newName, []string{tl}))
	if err := v.Decider.AddNote(c.note.Latest, engine.EvNoted, Who,
		fmt.Sprintf("Renumbered from #%d to #%d: the number is taken by %s", c.Number, n, c.Others[0])); err != nil {
		errs = append(errs, err)
	}
	v.Log.Info("issue note renumbered", "from", c.Own, "to", newName, "by", c.Others)
	return errors.Join(errs...)
}

// adoptable finds the leftover of an interrupted renumbering of this note: a
// file with the note's first issue id in its panopticon key, a free different
// number that equals its own id key, and the renumber thread line for the old
// number. A duplicate without that line is not adopted. It returns the thread
// line the file holds.
func (v *Vault) adoptable(c *Clash) (name string, number int, line string, ok bool, err error) {
	ents, err := os.ReadDir(v.Dir)
	if err != nil {
		return "", 0, "", false, err
	}
	want := strconv.FormatInt(c.note.First, 10)
	marker := fmt.Sprintf("panopticon: renumbered from #%d:", c.Number)
	for _, e := range ents {
		if e.IsDir() || e.Name() == c.Own || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		m := leadingNumber.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		k, _ := strconv.Atoi(m[1])
		if k == c.Number {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(v.Dir, e.Name()))
		if err != nil || frontmatterValue(string(raw), "panopticon") != want || frontmatterValue(string(raw), "id") != strconv.Itoa(k) {
			continue
		}
		found := ""
		for _, l := range ThreadLines(string(raw)) {
			if ownLine.MatchString(l) && strings.Contains(l, marker) {
				found = l
			}
		}
		if found == "" {
			continue
		}
		if o, err := v.others(k, e.Name()); err != nil || len(o) > 0 {
			continue
		}
		return e.Name(), k, found, true, nil
	}
	return "", 0, "", false, nil
}

// stillOwn reports whether the file at path still names the note's first issue
// in its panopticon key.
func (v *Vault) stillOwn(path string, first int64) bool {
	raw, err := os.ReadFile(path)
	return err == nil && frontmatterValue(string(raw), "panopticon") == strconv.FormatInt(first, 10)
}
