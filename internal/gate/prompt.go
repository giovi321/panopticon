package gate

import (
	_ "embed"
	"strings"
)

//go:embed prompt.md
var prompt string

// Prompt is the gate's built-in instructions.
func Prompt() string { return strings.TrimSpace(prompt) }

// Instructions is the instructions field of a request: the built-in prompt
// and, after it, the owner's own words. The owner's text is trusted; the
// bundle never is.
func Instructions(owner string) string {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return Prompt()
	}
	return Prompt() + "\n\nOwner instructions:\n" + owner
}
