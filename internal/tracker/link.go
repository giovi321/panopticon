package tracker

import "github.com/giovi321/panopticon/internal/config"

// NoteLink fills the vault.note_link template with the note's file name:
// without .md, percent-encoded, spaces as %20. It is "" when the template
// or the file is empty.
func NoteLink(template, file string) string { return config.NoteLink(template, file) }
