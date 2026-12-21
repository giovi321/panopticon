package gate

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/triage"
)

// Bundle limits.
const (
	// HistoryEvents is how many of an issue's last events a section shows.
	HistoryEvents = 20
	// OpeningsWindow is how far back earlier openings of a fingerprint count.
	OpeningsWindow = 30 * 24 * time.Hour
	// RelatedWindow is how far back issues of the same rule count when they
	// are no longer open.
	RelatedWindow = 24 * time.Hour
	// relatedMax bounds the related issues read before the size cut; it is
	// also the upper bound of gate.bundle.related_max.
	relatedMax = 100
	// relatedEvents is how many of a related issue's last events show.
	relatedEvents = 2
	// clipRelatedEvent bounds the text of one of those events.
	clipRelatedEvent = 200
	// ruleDecisions is how many recent decisions of a rule the bundle shows.
	ruleDecisions = 5
	// clipEvent and clipTitle bound free text.
	clipEvent = 600
	clipTitle = 160
	clipAttrs = 800
)

// Pending is one event waiting for the gate: the gated deliveries of one
// event, one per paging channel, share one decision.
type Pending struct {
	EventID  int64
	IssueID  int64
	RuleID   int64
	RuleType string
	Kind     string
	Node     string
	Severity string
	// Channels and DeliveryIDs are the gated rows of the event, in the same
	// order.
	Channels    []string
	DeliveryIDs []int64
	// Created is the oldest of the rows, GateUntil the earliest deadline.
	Created   time.Time
	GateUntil time.Time
	// AnswerID is the id the AI answers by and the section is titled with;
	// 0 means EventID. A late review answers by decision id and sets it.
	AnswerID int64
}

func (p Pending) answerID() int64 {
	if p.AnswerID != 0 {
		return p.AnswerID
	}
	return p.EventID
}

// BuildOpts changes the words of a bundle: Header is the line after the
// title (default: every id below is an event id to answer), Noun the section
// title word (default "Event").
type BuildOpts struct {
	Header string
	Noun   string
}

// Reader is what the bundle reads: the store, the engine's rules and the
// state's items and map.
type Reader interface {
	Issue(id int64) (engine.Issue, bool, error)
	Event(id int64) (channels.Event, bool, error)
	// EventsOf lists the events of an issue up to and including event upTo.
	EventsOf(issueID, upTo int64) ([]channels.Event, error)
	// EventsTail lists the last n events of an issue, oldest first.
	EventsTail(issueID int64, n int) ([]channels.Event, error)
	Rule(id int64) (engine.Rule, bool, error)
	// IssuesByFingerprint lists earlier openings of a fingerprint since a
	// time, except one issue.
	IssuesByFingerprint(fingerprint string, since time.Time, exclude int64) ([]engine.Issue, error)
	// IssuesOfRuleSince lists the open issues of a rule and those opened
	// since a time, on any node.
	IssuesOfRuleSince(ruleID int64, since time.Time) ([]engine.Issue, error)
	OpenIssuesOnNode(node string) ([]engine.Issue, error)
	// Parents lists the nodes a node depends on, from the map.
	Parents(node string) []string
	// ItemAttributes is the value and the attributes JSON of an item.
	ItemAttributes(node, key string) (value string, attrs json.RawMessage, ok bool)
	// ItemValue is the current value and unit of an item.
	ItemValue(node, key string) (value, unit string, ok bool)
	IssueGateState(issueID int64) (first, last channels.GateDecision, ok bool, err error)
	GateDecisions(f channels.GateFilter) ([]channels.GateDecision, error)
	GateFeedbackExamples(ruleID int64, n int) ([]channels.GateExample, error)
}

// evData is what one event's section shows.
type evData struct {
	p        Pending
	event    channels.Event
	hasEvent bool
	issue    engine.Issue
	hasIssue bool
	rule     engine.Rule
	hasRule  bool
	history  []channels.Event
	earlier  []engine.Issue
	note     string
	itemVal  string
	attrs    string
	first    channels.GateDecision
	last     channels.GateDecision
	hasState bool
}

type related struct {
	issue engine.Issue
	why   []string
	state string
	// distance is 0 for an issue on a node of the batch, 1 on a node the
	// batch's nodes depend on, 2 for the rest.
	distance int
	rule     engine.Rule
	hasRule  bool
	itemVal  string
	itemUnit string
	hasItem  bool
	events   []channels.Event
}

// shared is what the sections after the events show.
type shared struct {
	related []related
	// leftOut counts related issues cut by gate.bundle.related_max.
	leftOut  int
	ruleDecs map[int64][]channels.GateDecision
	ruleOrd  []int64
	examples []channels.GateExample
}

// params are the size knobs the cut turns down, least important first.
type params struct {
	examples, history, related, text int
	// relatedBytes caps the related section (0: no cap).
	relatedBytes int
}

// Build writes the decision bundle of a batch: markdown, one section per
// event with its id, then the sections the events share. Every free text
// goes through triage.StripSecrets. When the bundle is longer than
// cfg.MaxBundleBytes it is cut from the least important section up: the
// feedback examples, then the older events of each issue, then the related
// issues; the event sections themselves are never cut. ids are the event
// ids of the batch, in order.
func Build(r Reader, batch []Pending, cfg Config, now time.Time) (string, []int64, error) {
	return BuildWith(r, batch, cfg, now, BuildOpts{})
}

// BuildWith is Build with the header and the section noun of opts.
func BuildWith(r Reader, batch []Pending, cfg Config, now time.Time, opts BuildOpts) (string, []int64, error) {
	if opts.Header == "" {
		opts.Header = "Every id below is an event id to answer."
	}
	if opts.Noun == "" {
		opts.Noun = "Event"
	}
	if len(batch) == 0 {
		return "", nil, fmt.Errorf("gate: empty batch")
	}
	ids := make([]int64, 0, len(batch))
	inBatch := map[int64]bool{}
	for _, p := range batch {
		ids = append(ids, p.answerID())
		inBatch[p.IssueID] = true
	}
	evs := make([]evData, 0, len(batch))
	for _, p := range batch {
		d, err := gather(r, p, now)
		if err != nil {
			return "", nil, err
		}
		evs = append(evs, d)
	}
	sh, err := gatherShared(r, evs, inBatch, cfg, now)
	if err != nil {
		return "", nil, err
	}
	pr := params{examples: len(sh.examples), history: HistoryEvents, related: len(sh.related), text: clipEvent, relatedBytes: cfg.RelatedMaxBytes}
	max := cfg.MaxBundleBytes
	for {
		out := render(evs, sh, pr, now, opts)
		if max <= 0 || len(out) <= max {
			return out, ids, nil
		}
		switch {
		case pr.examples > 0:
			pr.examples /= 2
		case pr.history > 0:
			pr.history /= 2
		case pr.related > 0:
			pr.related /= 2
		case pr.text > 300:
			pr.text /= 2
		default:
			// Nothing is left to cut but the event sections, which stay.
			return out, ids, nil
		}
	}
}

func gather(r Reader, p Pending, now time.Time) (evData, error) {
	d := evData{p: p}
	var err error
	if d.event, d.hasEvent, err = r.Event(p.EventID); err != nil {
		return d, err
	}
	if d.issue, d.hasIssue, err = r.Issue(p.IssueID); err != nil {
		return d, err
	}
	if p.RuleID != 0 {
		if d.rule, d.hasRule, err = r.Rule(p.RuleID); err != nil {
			return d, err
		}
	}
	if d.history, err = r.EventsOf(p.IssueID, p.EventID); err != nil {
		return d, err
	}
	for i := len(d.history) - 1; i >= 0; i-- {
		if d.history[i].Kind == engine.EvAgentNote {
			d.note = d.history[i].Text
			break
		}
	}
	if d.hasIssue {
		if d.earlier, err = r.IssuesByFingerprint(d.issue.Fingerprint, now.Add(-OpeningsWindow), d.issue.ID); err != nil {
			return d, err
		}
		if d.issue.ItemKey != "" {
			if v, a, ok := r.ItemAttributes(d.issue.Node, d.issue.ItemKey); ok {
				d.itemVal = v
				if len(a) > 0 {
					d.attrs = triage.StripJSONSecrets(a)
				}
			}
		}
	}
	if d.first, d.last, d.hasState, err = r.IssueGateState(p.IssueID); err != nil {
		return d, err
	}
	return d, nil
}

func gatherShared(r Reader, evs []evData, inBatch map[int64]bool, cfg Config, now time.Time) (shared, error) {
	var sh shared
	byID := map[int64]*related{}
	var order []int64
	add := func(is engine.Issue, why string) {
		if inBatch[is.ID] {
			return
		}
		if x, ok := byID[is.ID]; ok {
			for _, w := range x.why {
				if w == why {
					return
				}
			}
			x.why = append(x.why, why)
			return
		}
		byID[is.ID] = &related{issue: is, why: []string{why}}
		order = append(order, is.ID)
	}
	rules := map[int64]bool{}
	nodes := map[string]bool{}
	parents := map[string]bool{}
	for _, d := range evs {
		if d.p.RuleID != 0 && !rules[d.p.RuleID] {
			rules[d.p.RuleID] = true
			sh.ruleOrd = append(sh.ruleOrd, d.p.RuleID)
			list, err := r.IssuesOfRuleSince(d.p.RuleID, now.Add(-RelatedWindow))
			if err != nil {
				return sh, err
			}
			for _, is := range list {
				add(is, "same rule")
			}
			recs, err := r.GateDecisions(channels.GateFilter{RuleID: d.p.RuleID, Limit: ruleDecisions})
			if err != nil {
				return sh, err
			}
			if sh.ruleDecs == nil {
				sh.ruleDecs = map[int64][]channels.GateDecision{}
			}
			sh.ruleDecs[d.p.RuleID] = recs
		}
		node := d.p.Node
		if node == "" && d.hasIssue {
			node = d.issue.Node
		}
		if node == "" || nodes[node] {
			continue
		}
		nodes[node] = true
		list, err := r.OpenIssuesOnNode(node)
		if err != nil {
			return sh, err
		}
		for _, is := range list {
			add(is, "same node")
		}
		for _, parent := range r.Parents(node) {
			parents[parent] = true
			plist, err := r.OpenIssuesOnNode(parent)
			if err != nil {
				return sh, err
			}
			for _, is := range plist {
				add(is, "parent node "+parent)
			}
		}
	}
	// Nearest node first, then the same rule, then newest.
	for _, id := range order {
		x := byID[id]
		switch {
		case nodes[x.issue.Node]:
			x.distance = 0
		case parents[x.issue.Node]:
			x.distance = 1
		default:
			x.distance = 2
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, b := byID[order[i]], byID[order[j]]
		if a.distance != b.distance {
			return a.distance < b.distance
		}
		ra, rb := hasWhy(a, "same rule"), hasWhy(b, "same rule")
		if ra != rb {
			return ra
		}
		return a.issue.ID > b.issue.ID
	})
	keep := min(cfg.RelatedMax, relatedMax)
	if keep < 0 {
		keep = 0
	}
	if len(order) > keep {
		sh.leftOut = len(order) - keep
		order = order[:keep]
	}
	for _, id := range order {
		x := byID[id]
		_, last, ok, err := r.IssueGateState(id)
		if err != nil {
			return sh, err
		}
		if ok {
			x.state = decisionText(last)
		}
		if x.issue.RuleID != 0 {
			if x.rule, x.hasRule, err = r.Rule(x.issue.RuleID); err != nil {
				return sh, err
			}
		}
		if x.issue.ItemKey != "" {
			x.itemVal, x.itemUnit, x.hasItem = r.ItemValue(x.issue.Node, x.issue.ItemKey)
		}
		if x.events, err = r.EventsTail(id, relatedEvents); err != nil {
			return sh, err
		}
		sh.related = append(sh.related, *x)
	}
	if cfg.FeedbackExamples > 0 {
		seen := map[[2]int64]bool{}
		// The first rule's examples first, then every rule's.
		for _, rid := range append(append([]int64{}, sh.ruleOrd...), 0) {
			ex, err := r.GateFeedbackExamples(rid, cfg.FeedbackExamples)
			if err != nil {
				return sh, err
			}
			for _, e := range ex {
				k := [2]int64{e.Decision.ID, e.Feedback.ID}
				if seen[k] || len(sh.examples) >= cfg.FeedbackExamples {
					continue
				}
				seen[k] = true
				sh.examples = append(sh.examples, e)
			}
		}
	}
	return sh, nil
}

func hasWhy(x *related, w string) bool {
	for _, v := range x.why {
		if v == w {
			return true
		}
	}
	return false
}

func decisionText(d channels.GateDecision) string {
	s := d.Decision
	if d.Reason != "" {
		s += ": " + clean(d.Reason, 200)
	}
	return s
}

// clean strips secrets, folds whitespace to single spaces and clips to n
// runes.
func clean(s string, n int) string {
	s = triage.StripSecrets(s)
	s = strings.Join(strings.Fields(s), " ")
	return clipRunes(s, n)
}

func clipRunes(s string, n int) string {
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "..."
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.UTC().Format("2006-01-02 15:04Z")
}

func render(evs []evData, sh shared, pr params, now time.Time, opts BuildOpts) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Gate batch\n\nNow: %s. Items in this batch: %d. %s\n", stamp(now), len(evs), opts.Header)
	for _, d := range evs {
		renderEvent(&b, d, pr, now, opts.Noun)
	}
	if len(sh.related) > 0 {
		renderRelated(&b, sh, pr)
	}
	for _, rid := range sh.ruleOrd {
		recs := sh.ruleDecs[rid]
		if len(recs) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n## Recent gate decisions on rule %d\n", rid)
		for _, c := range recs {
			fmt.Fprintf(&b, "- %s %s %s, issue %s, source %s\n", stamp(c.Created), c.Decision, clean(c.Reason, 200), engine.LocalRef(c.IssueID), c.Source)
		}
	}
	if len(sh.examples) > 0 {
		b.WriteString("\n## Past owner and review verdicts\n")
		for i, e := range sh.examples {
			if i >= pr.examples {
				fmt.Fprintf(&b, "- ... and %d more\n", len(sh.examples)-i)
				break
			}
			fmt.Fprintf(&b, "- rule %d, issue %s: the gate chose %s (%s); %s said %s", e.Decision.RuleID, engine.LocalRef(e.Decision.IssueID),
				e.Decision.Decision, clean(e.Decision.Reason, 160), e.Feedback.Origin, e.Feedback.Verdict)
			if e.Feedback.Note != "" {
				fmt.Fprintf(&b, " (%s)", clean(e.Feedback.Note, 160))
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// renderRelated writes the related issues: lines until the next block would
// pass the byte cap or the count the whole-bundle cut allows, then one line
// saying how many were left out, counting the cut of gate.bundle.related_max.
func renderRelated(b *strings.Builder, sh shared, pr params) {
	head := fmt.Sprintf("\n## Related issues (%d)\n", len(sh.related)+sh.leftOut)
	// The closing line is budgeted for up front so the section stays under
	// the cap with it.
	reserve := len(leftOutLine(len(sh.related) + sh.leftOut))
	used := len(head)
	var body strings.Builder
	shown := 0
	for i, x := range sh.related {
		if i >= pr.related {
			break
		}
		blk := relatedBlock(x)
		if pr.relatedBytes > 0 && used+len(blk)+reserve > pr.relatedBytes {
			break
		}
		body.WriteString(blk)
		used += len(blk)
		shown++
	}
	b.WriteString(head)
	b.WriteString(body.String())
	if left := len(sh.related) - shown + sh.leftOut; left > 0 {
		b.WriteString(leftOutLine(left))
	}
}

func leftOutLine(n int) string {
	return fmt.Sprintf("- ... and %d more related issues left out (cap)\n", n)
}

func relatedBlock(x related) string {
	var b strings.Builder
	is := x.issue
	fmt.Fprintf(&b, "- %s \"%s\" node %s, %s, %s; %s", engine.LocalRef(is.ID), clean(is.Title, clipTitle), is.Node, is.State, is.Severity, strings.Join(x.why, ", "))
	if x.state != "" {
		fmt.Fprintf(&b, "; gate %s", x.state)
	}
	b.WriteString("\n")
	var parts []string
	if x.hasRule {
		parts = append(parts, fmt.Sprintf("rule %s", clean(x.rule.Name, clipTitle)))
	}
	if x.hasItem {
		parts = append(parts, fmt.Sprintf("item %s = %s%s", clean(is.ItemKey, 80), clean(x.itemVal, 80), clean(x.itemUnit, 16)))
	} else if is.ItemKey != "" {
		parts = append(parts, fmt.Sprintf("item %s", clean(is.ItemKey, 80)))
	}
	if x.hasRule {
		parts = append(parts, fmt.Sprintf("raise \"%s\"", clean(x.rule.Raise, 120)), fmt.Sprintf("clear \"%s\"", clean(x.rule.Clear, 120)))
	}
	parts = append(parts, "severity "+is.Severity, "opened "+stamp(is.Opened))
	fmt.Fprintf(&b, "  %s\n", strings.Join(parts, ", "))
	for _, e := range x.events {
		fmt.Fprintf(&b, "  - %s %s %s: %s\n", stamp(e.At), e.Kind, clean(e.Who, 40), clean(e.Text, clipRelatedEvent))
	}
	return b.String()
}

func renderEvent(b *strings.Builder, d evData, pr params, now time.Time, noun string) {
	fmt.Fprintf(b, "\n## %s %d\n", noun, d.p.answerID())
	kind, text, at := d.p.Kind, "", time.Time{}
	if d.hasEvent {
		kind, text, at = d.event.Kind, d.event.Text, d.event.At
	}
	fmt.Fprintf(b, "- kind %s at %s: %s\n", kind, stamp(at), clean(text, pr.text))
	if d.hasIssue {
		is := d.issue
		fmt.Fprintf(b, "- issue %s \"%s\", node %s, item %s", engine.LocalRef(is.ID), clean(is.Title, clipTitle), is.Node, is.ItemKey)
		fmt.Fprintf(b, ", severity %s, state %s, opened %s, informational %v, earlier openings in 30 days %d\n",
			is.Severity, is.State, stamp(is.Opened), is.Informational, len(d.earlier))
	} else {
		fmt.Fprintf(b, "- issue %s (not readable), node %s, severity %s\n", engine.LocalRef(d.p.IssueID), d.p.Node, d.p.Severity)
	}
	if d.hasRule {
		ru := d.rule
		fmt.Fprintf(b, "- rule %d \"%s\", type %s, severity %s, raise \"%s\", clear \"%s\", track %s, gate mode %s\n",
			ru.ID, clean(ru.Name, clipTitle), ru.Type, ru.Severity, clean(ru.Raise, 120), clean(ru.Clear, 120), orDash(ru.Track), orDash(ru.Gate))
	}
	if d.hasState && d.last.Decision == channels.GateHold {
		fmt.Fprintf(b, "- previously held: %s (decision %d, %s, source %s)\n", clean(d.last.Reason, 300), d.last.ID, stamp(d.last.Created), d.last.Source)
	} else if d.hasState {
		fmt.Fprintf(b, "- last gate decision on the issue: %s (decision %d, %s)\n", decisionText(d.last), d.last.ID, stamp(d.last.Created))
	}
	if len(d.p.Channels) > 0 {
		fmt.Fprintf(b, "- paging channels: %s\n", strings.Join(d.p.Channels, ", "))
	}
	if d.attrs != "" || d.itemVal != "" {
		fmt.Fprintf(b, "- item %s value %s", d.issue.ItemKey, clean(d.itemVal, 80))
		if d.attrs != "" {
			fmt.Fprintf(b, ", attributes %s", clean(d.attrs, clipAttrs))
		}
		b.WriteString("\n")
	}
	if d.note != "" {
		fmt.Fprintf(b, "- latest triage note: %s\n", clean(d.note, 600))
	}
	if len(d.earlier) > 0 {
		b.WriteString("- earlier openings:")
		for i, e := range d.earlier {
			if i >= 5 {
				fmt.Fprintf(b, " ... and %d more", len(d.earlier)-i)
				break
			}
			fmt.Fprintf(b, " %s opened %s resolved %s;", engine.LocalRef(e.ID), stamp(e.Opened), stamp(e.Resolved))
		}
		b.WriteString("\n")
	}
	if pr.history > 0 && len(d.history) > 0 {
		h := d.history
		cut := 0
		if len(h) > pr.history {
			cut = len(h) - pr.history
			h = h[cut:]
		}
		b.WriteString("- last events of the issue:\n")
		if cut > 0 {
			fmt.Fprintf(b, "  - ... and %d older\n", cut)
		}
		for _, e := range h {
			fmt.Fprintf(b, "  - %s %s %s: %s\n", stamp(e.At), e.Kind, e.Who, clean(e.Text, 200))
		}
	} else if len(d.history) > 0 {
		fmt.Fprintf(b, "- ... and %d events of the issue\n", len(d.history))
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
