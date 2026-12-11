package engine

import "fmt"

// Triage event kinds (M5). A request is EvTriageRequested (routing.go); a run
// records EvTriageStarted, then either EvAgentNote, whose actor is the target
// that answered, or EvTriageFailed.
const (
	EvTriageStarted = "triage_started"
	EvAgentNote     = "agent_note"
	EvTriageFailed  = "triage_failed"
)

// Rule triage settings: when a rule's issues go to the triage targets.
const (
	TriageOnOpen    = "on_open"
	TriageOnRequest = "on_request"
	TriageOff       = "off"
)

// Triage states of an issue, for the thinking orb.
const (
	TriageIdle     = "idle"
	TriageThinking = "thinking"
	TriageAnswered = "answered"
	TriageFailed   = "failed"
)

func (r *Rule) normalizeTriage() error {
	if r.Triage == "" {
		r.Triage = TriageOnRequest
	}
	switch r.Triage {
	case TriageOnOpen, TriageOnRequest, TriageOff:
		return nil
	}
	return fmt.Errorf("triage %q: must be %s, %s or %s", r.Triage, TriageOnOpen, TriageOnRequest, TriageOff)
}

// TriageStateOf derives the triage state from an issue's events: the latest
// triage event decides.
func TriageStateOf(evs []Event) string {
	for i := len(evs) - 1; i >= 0; i-- {
		switch evs[i].Kind {
		case EvTriageStarted:
			return TriageThinking
		case EvAgentNote:
			return TriageAnswered
		case EvTriageFailed:
			return TriageFailed
		}
	}
	return TriageIdle
}
