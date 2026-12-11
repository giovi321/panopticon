package tracker

// NoteFields are the frontmatter fields of a note that the owner edits;
// Panopticon shows them read only.
type NoteFields struct {
	Status     string `json:"status,omitempty"`
	Priority   string `json:"priority,omitempty"`
	NextAction string `json:"nextAction,omitempty"`
}

func readFields(note string) NoteFields {
	return NoteFields{
		Status:     frontmatterValue(note, "status"),
		Priority:   frontmatterValue(note, "priority"),
		NextAction: frontmatterValue(note, "next_action"),
	}
}
