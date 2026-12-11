package tracker_test

import (
	"testing"

	"github.com/giovi321/panopticon/internal/tracker"
)

func TestNoteLink(t *testing.T) {
	if got := tracker.NoteLink("", "246 a.md"); got != "" {
		t.Errorf("empty template: %q", got)
	}
	tpl := "obsidian://open?vault=Notes&file=Issues/{file}"
	if got := tracker.NoteLink(tpl, "246 a.md"); got != "obsidian://open?vault=Notes&file=Issues/246%20a" {
		t.Errorf("space: %q", got)
	}
	if got := tracker.NoteLink(tpl, "1 a#b^c[d]e.md"); got != "obsidian://open?vault=Notes&file=Issues/1%20a%23b%5Ec%5Bd%5De" {
		t.Errorf("specials: %q", got)
	}
	if got := tracker.NoteLink(tpl, "250 backup & restore+x=y.md"); got != "obsidian://open?vault=Notes&file=Issues/250%20backup%20%26%20restore%2Bx%3Dy" {
		t.Errorf("query chars: %q", got)
	}
	if got := tracker.NoteLink(tpl, ""); got != "" {
		t.Errorf("no file: %q", got)
	}
}
