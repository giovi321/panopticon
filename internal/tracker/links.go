package tracker

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/giovi321/panopticon/internal/channels"
)

// LinkRowsKey is the meta key that marks the link rows as rewritten.
const LinkRowsKey = "vault_link_rows_issues"

// linkRow is the "Panopticon" row of a note's state table.
func linkRow(publicURL string, number int) string {
	ref := fmt.Sprintf("#%d", number)
	if u := channels.IssueLink(publicURL, ref); u != "" {
		return fmt.Sprintf("|Panopticon|[issue %s](%s)|", ref, u)
	}
	return fmt.Sprintf("|Panopticon|issue %s|", ref)
}

// rewriteLinkRows replaces the link row in every note Panopticon created,
// once. It skips notes that are gone and files that are not Panopticon's
// (no panopticon key naming the note's first issue). The meta key is set only
// when every present note was written. It holds v.mu and the directory lock.
func (v *Vault) rewriteLinkRows() error {
	if done, err := v.Store.MetaDone(LinkRowsKey); err != nil || done {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	unlock, err := v.dirLock()
	if err != nil {
		return err
	}
	defer unlock()
	notes, err := v.Store.OwnNotes()
	if err != nil {
		return err
	}
	complete := true
	for _, n := range notes {
		path, err := v.locate(&n) // follows a rename by the owner
		if err != nil {
			if errors.Is(err, os.ErrNotExist) || channels.IsPermanent(err) {
				continue // gone
			}
			v.Log.Warn("link row not rewritten", "file", n.File, "err", err)
			complete = false
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			v.Log.Warn("link row not rewritten", "file", n.File, "err", err)
			complete = false
			continue
		}
		note := string(raw)
		if frontmatterValue(note, "panopticon") != fmt.Sprint(n.First) {
			continue // not a file Panopticon created
		}
		lines, nl := splitLines(note)
		for i, l := range lines {
			if strings.HasPrefix(l, "|Panopticon|") {
				lines[i] = linkRow(v.PublicURL, n.Number)
				break
			}
		}
		if out := strings.Join(lines, nl); out != note {
			if err := writeAtomic(path, []byte(out)); err != nil {
				v.Log.Warn("link row not rewritten", "file", n.File, "err", err)
				complete = false
			}
		}
	}
	if !complete {
		return nil
	}
	return v.Store.SetMeta(LinkRowsKey, "done")
}
