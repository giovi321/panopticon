package smartreview

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/giovi321/panopticon/internal/ai"
	"github.com/giovi321/panopticon/internal/disks"
	"github.com/giovi321/panopticon/internal/store"
)

//go:embed prompt.md
var prompt string

// Instructions is the review prompt: what the target is asked to do and the
// reply it must give. It is sent in the payload field instructions, not in the bundle.
func Instructions() string { return strings.TrimSpace(prompt) }

// PayloadKind is the kind of the payload sent to targets that serialise it.
const PayloadKind = ai.KindSmartReview

// Limits of a bundle.
const (
	// DefaultMaxBytes caps a bundle when the input gives no cap.
	DefaultMaxBytes = 60000
	// MaxTests and MaxReviews are how many past tests and reviews are listed.
	MaxTests   = 12
	MaxReviews = 6
	// HistoryMonths is how far back the counters are read.
	HistoryMonths = 12

	minReportBytes  = 500
	minHistoryBytes = 400
)

// Drive describes the reviewed drive.
type Drive struct {
	Host         string
	Component    string
	Name         string // current device name, for example sda
	Model        string
	Serial       string
	Firmware     string
	Capacity     string
	Rotation     string
	PowerOnHours int64
}

// HistoryPoint is one value of a counter at a time.
type HistoryPoint struct {
	At time.Time
	V  float64
}

// Series is the history of one disk_* item of the drive.
type Series struct {
	Item   string
	Points []HistoryPoint
}

// Member is one drive of a group, as the layout and the stored results know it.
// For a partner the bundle shows the member's own condition only: its
// counters, its newest test and its base verdict. Its final verdict is never
// shown, since it may have been raised because of the drive under review.
type Member struct {
	// Component is the member's disk component; the service uses it to fill
	// LatestTest and BaseVerdict when the caller left them empty.
	Component      string
	Device         string
	Serial         string
	Score          *int
	LatestTest     string // result of the newest test, "" when none
	LatestTestType string // type of the newest test (short, long), "" when unknown
	// Pending, Reallocated and OfflineUncor are the member's current sector
	// counters; nil when unknown.
	Pending      *float64
	Reallocated  *float64
	OfflineUncor *float64
	// BaseVerdict is the base verdict of the member's newest review: its
	// verdict on its own evidence, before any raise for a partner. "" when
	// unknown, also for a review stored before base verdicts were kept.
	BaseVerdict string
}

// Group is an array the drive belongs to.
type Group struct {
	Name       string
	Level      string
	State      string
	SyncAction string
	Members    []Member
}

// BundleInput is everything a bundle is built from. The caller gathers it;
// BuildBundle reads nothing else.
type BundleInput struct {
	Now      time.Time
	MaxBytes int
	Trigger  string // test, score_drop, manual

	Drive Drive
	// Test is the test that triggered the review; nil for a review that no
	// test triggered.
	Test *store.SmartTest
	// Report is the SMART report JSON to show; empty uses Test's payload.
	Report []byte

	Series  []Series
	Tests   []store.SmartTest   // past tests of the drive, any order
	Reviews []store.SmartReview // past reviews of the drive, any order

	Groups []Group

	Score        *int
	ScoreReasons []disks.Reason

	// Decision is the verdict computed by Decide; nil leaves the section out.
	Decision *Decision
}

type section struct {
	title string
	lead  string // text before the body, outside any code fence
	body  string
	json  bool // body is JSON text, written inside a code fence
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return "unknown"
	}
	return t.UTC().Format("2006-01-02 15:04Z")
}

func day(t time.Time) string {
	if t.IsZero() {
		return "unknown"
	}
	return t.UTC().Format("2006-01-02")
}

func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "unknown"
	}
	return s
}

// cell makes a value safe for a table cell or a one-line field.
func cell(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.ReplaceAll(s, "|", "/")
}

// clip cuts s to at most n bytes, at a line end when one is near, and marks
// the cut.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	note := fmt.Sprintf("\n[truncated: %d of %d bytes]\n", n, len(s))
	keep := n - len(note)
	if keep < 0 {
		keep = 0
	}
	cut := s[:keep]
	if i := strings.LastIndexByte(cut, '\n'); i > keep/2 {
		cut = cut[:i]
	}
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut + note
}

func driveSection(in BundleInput) string {
	d := in.Drive
	var b strings.Builder
	fmt.Fprintf(&b, "Drive: serial %s, component %s, host %s\n", orNone(d.Serial), orNone(d.Component), orNone(d.Host))
	b.WriteString("Device letters change between boots; the serial is the identity of the drive.\n")
	fmt.Fprintf(&b, "- Device now: %s\n", orNone(d.Name))
	fmt.Fprintf(&b, "- Model: %s\n", orNone(d.Model))
	fmt.Fprintf(&b, "- Firmware: %s\n", orNone(d.Firmware))
	fmt.Fprintf(&b, "- Capacity: %s\n", orNone(d.Capacity))
	fmt.Fprintf(&b, "- Rotation: %s\n", orNone(d.Rotation))
	fmt.Fprintf(&b, "- Power-on hours: %d\n", d.PowerOnHours)
	fmt.Fprintf(&b, "- Review trigger: %s\n", orNone(in.Trigger))
	fmt.Fprintf(&b, "- Reviewed at: %s\n", stamp(in.Now))
	return b.String()
}

func testSection(in BundleInput) string {
	t := in.Test
	if t == nil {
		return "No test triggered this review.\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "- Type: %s\n", orNone(t.Type))
	fmt.Fprintf(&b, "- Started: %s\n", stamp(t.StartedAt))
	fmt.Fprintf(&b, "- Ended: %s\n", stamp(t.EndedAt))
	fmt.Fprintf(&b, "- Result: %s\n", orNone(t.Result))
	fmt.Fprintf(&b, "- Detail: %s\n", cell(t.Detail))
	if t.LBAFirstError != nil {
		fmt.Fprintf(&b, "- First failing LBA: %d\n", *t.LBAFirstError)
	} else {
		b.WriteString("- First failing LBA: none\n")
	}
	fmt.Fprintf(&b, "- Retries: %d\n", t.Retries)
	if t.ReportLost {
		b.WriteString("- The agent could not read the report after this test.\n")
	}
	return b.String()
}

// reportText is the smartctl sections of the payload as indented JSON.
func reportText(in BundleInput) string {
	raw := in.Report
	if len(raw) == 0 && in.Test != nil {
		raw = in.Test.Payload
	}
	if len(raw) == 0 {
		return "No report is stored for this test.\n"
	}
	var top map[string]json.RawMessage
	var v any
	if err := json.Unmarshal(raw, &top); err == nil {
		if sm, ok := top["smartctl"]; ok {
			raw = sm
		}
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return "The stored report is not readable.\n"
	}
	out, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "The stored report is not readable.\n"
	}
	return string(out)
}

// exitBitNames are the smartctl exit status bits the agent keeps (bits 2 to 7).
var exitBitNames = []struct {
	bit  int
	text string
}{
	{4, "a SMART command failed"},
	{8, "disk failing"},
	{16, "prefail attributes at or below threshold"},
	{32, "attributes at or below threshold in the past"},
	{64, "error log holds errors"},
	{128, "self-test log holds errors"},
}

// exitBitsLine states the smartctl exit status of the report in words; empty
// when the agent sent none.
func exitBitsLine(in BundleInput) string {
	raw := in.Report
	if len(raw) == 0 && in.Test != nil {
		raw = in.Test.Payload
	}
	var top struct {
		Bits int `json:"smartctl_exit_bits"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &top) != nil || top.Bits <= 0 {
		return ""
	}
	var words []string
	for _, n := range exitBitNames {
		if top.Bits&n.bit != 0 {
			words = append(words, n.text)
		}
	}
	line := fmt.Sprintf("smartctl exit status: %d", top.Bits)
	if len(words) > 0 {
		line += " (" + strings.Join(words, "; ") + ")"
	}
	return line + "\n\n"
}

func num(v float64) string { return fmt.Sprintf("%g", v) }

// seriesLine reduces one counter: one value per week when it changed over the
// window, its first and last value when it did not.
func seriesLine(s Series, from time.Time) string {
	var pts []HistoryPoint
	for _, p := range s.Points {
		if !p.At.Before(from) {
			pts = append(pts, p)
		}
	}
	if len(pts) == 0 {
		return fmt.Sprintf("- %s: no values in the last %d months\n", s.Item, HistoryMonths)
	}
	sort.SliceStable(pts, func(i, j int) bool { return pts[i].At.Before(pts[j].At) })
	first, last := pts[0], pts[len(pts)-1]
	changed := false
	for _, p := range pts {
		if p.V != first.V {
			changed = true
			break
		}
	}
	if !changed {
		return fmt.Sprintf("- %s: first=%s (%s), last=%s (%s), unchanged\n",
			s.Item, num(first.V), day(first.At), num(last.V), day(last.At))
	}
	type week struct {
		key string
		v   float64
	}
	var weeks []week
	for _, p := range pts {
		y, w := p.At.UTC().ISOWeek()
		k := fmt.Sprintf("%d-W%02d", y, w)
		if n := len(weeks); n > 0 && weeks[n-1].key == k {
			weeks[n-1].v = p.V
			continue
		}
		weeks = append(weeks, week{k, p.V})
	}
	parts := make([]string, len(weeks))
	for i, w := range weeks {
		parts[i] = w.key + " " + num(w.v)
	}
	return fmt.Sprintf("- %s (one value per week): %s\n", s.Item, strings.Join(parts, "; "))
}

func historySection(in BundleInput) string {
	var b strings.Builder
	from := in.Now.AddDate(0, -HistoryMonths, 0)
	b.WriteString("Counters, last 12 months:\n")
	if len(in.Series) == 0 {
		b.WriteString("- none recorded\n")
	}
	series := append([]Series(nil), in.Series...)
	sort.SliceStable(series, func(i, j int) bool { return series[i].Item < series[j].Item })
	for _, s := range series {
		b.WriteString(seriesLine(s, from))
	}

	tests := append([]store.SmartTest(nil), in.Tests...)
	sort.SliceStable(tests, func(i, j int) bool { return tests[i].EndedAt.After(tests[j].EndedAt) })
	if len(tests) > MaxTests {
		tests = tests[:MaxTests]
	}
	b.WriteString("\nRecent tests (newest first):\n\n| date | type | result |\n| --- | --- | --- |\n")
	for _, t := range tests {
		fmt.Fprintf(&b, "| %s | %s | %s |\n", day(t.EndedAt), cell(t.Type), cell(t.Result))
	}
	if len(tests) == 0 {
		b.WriteString("| none | | |\n")
	}

	revs := append([]store.SmartReview(nil), in.Reviews...)
	sort.SliceStable(revs, func(i, j int) bool { return revs[i].CreatedAt.After(revs[j].CreatedAt) })
	if len(revs) > MaxReviews {
		revs = revs[:MaxReviews]
	}
	b.WriteString("\nRecent reviews (newest first):\n\n| date | verdict | confidence | base verdict | summary |\n| --- | --- | --- | --- | --- |\n")
	for _, r := range revs {
		v := r.Verdict
		if v == "" {
			v = r.State
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", day(r.CreatedAt), cell(v), cell(r.Confidence), orNone(r.BaseVerdict), cell(r.Summary))
	}
	if len(revs) == 0 {
		b.WriteString("| none | | | | |\n")
	}
	return b.String()
}

// arrayLead explains the member lines of the array section.
const arrayLead = "Each partner is shown by its own condition: its health score, its newest test, its sector counters " +
	"and its base verdict (its verdict on its own evidence, before any raise for its partners). Its final verdict is not shown, " +
	"because it may have been raised because of the drive under review.\n\n"

func counter(name string, v *float64) string {
	if v == nil {
		return name + " unknown"
	}
	return name + " " + num(*v)
}

// partnerSigns lists the partner's own signs of degradation: a failed newest
// test, pending, reallocated or offline uncorrectable sectors above 0, or a
// base verdict of replace_soon or worse. known is false when none of these
// values is known.
func partnerSigns(m Member) (signs []string, known bool) {
	known = m.LatestTest != "" || m.Pending != nil || m.Reallocated != nil || m.OfflineUncor != nil || m.BaseVerdict != ""
	if m.LatestTest == "failed" {
		signs = append(signs, "latest test failed")
	}
	for _, c := range []struct {
		name string
		v    *float64
	}{{"pending sectors", m.Pending}, {"reallocated sectors", m.Reallocated}, {"offline uncorrectable sectors", m.OfflineUncor}} {
		if c.v != nil && *c.v > 0 {
			signs = append(signs, c.name+" "+num(*c.v))
		}
	}
	if verdictRank(m.BaseVerdict) >= verdictRank("replace_soon") {
		signs = append(signs, "base verdict "+m.BaseVerdict)
	}
	return signs, known
}

func partnerLine(m Member, reviewed string) string {
	score := "none"
	if m.Score != nil {
		score = fmt.Sprintf("%d of 100", *m.Score)
	}
	if m.Serial != "" && m.Serial == reviewed {
		return fmt.Sprintf("- serial %s (the reviewed drive), device now %s: health score %s\n", m.Serial, orNone(m.Device), score)
	}
	test := orNone(m.LatestTest)
	if m.LatestTest != "" && m.LatestTestType != "" {
		test += " (" + m.LatestTestType + ")"
	}
	signs, known := partnerSigns(m)
	verdict := "none"
	switch {
	case !known:
		verdict = "unknown"
	case len(signs) > 0:
		verdict = strings.Join(signs, "; ")
	}
	return fmt.Sprintf("- serial %s, device now %s: partner's own condition: health score %s, latest test %s, %s, %s, %s, base verdict %s; degradation signs: %s\n",
		orNone(m.Serial), orNone(m.Device), score, cell(test),
		counter("pending sectors", m.Pending), counter("reallocated sectors", m.Reallocated),
		counter("offline uncorrectable sectors", m.OfflineUncor), orNone(m.BaseVerdict), verdict)
}

func arraySection(in BundleInput) string {
	if len(in.Groups) == 0 {
		return "The drive is in no array.\n"
	}
	var b strings.Builder
	b.WriteString(arrayLead)
	for _, g := range in.Groups {
		fmt.Fprintf(&b, "### %s (level %s, state %s, sync action %s)\n", orNone(g.Name), orNone(g.Level), orNone(g.State), orNone(g.SyncAction))
		for _, m := range g.Members {
			b.WriteString(partnerLine(m, in.Drive.Serial))
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

func scoreSection(in BundleInput) string {
	if in.Score == nil {
		return "No health score is available.\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Health score: %d of 100\n", *in.Score)
	if len(in.ScoreReasons) == 0 {
		b.WriteString("- no deductions\n")
	}
	for _, r := range in.ScoreReasons {
		fmt.Fprintf(&b, "- %s: %d points\n", cell(r.Label), r.Points)
	}
	return b.String()
}

func fenced(s string) string {
	if strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[") {
		return "```json\n" + s + "\n```\n"
	}
	return s
}

func render(secs []section) string {
	var b strings.Builder
	b.WriteString("# SMART review\n\n")
	for _, s := range secs {
		b.WriteString("## " + s.title + "\n")
		b.WriteString(s.lead)
		body := s.body
		if s.json {
			body = fenced(body)
		}
		b.WriteString(body)
		if !strings.HasSuffix(s.body, "\n") {
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// BuildBundle writes the review bundle as markdown within the size cap. When
// the whole is too large the SMART report is cut first, then the history; the
// drive, the array and the score are kept. The instructions are not part of the
// bundle.
func BuildBundle(in BundleInput) (string, error) {
	max := in.MaxBytes
	if max <= 0 {
		max = DefaultMaxBytes
	}
	secs := []section{
		{title: "Drive", body: driveSection(in)},
		{title: "This test", body: testSection(in)},
		{title: "SMART report", lead: exitBitsLine(in), body: reportText(in), json: true},
		{title: "History", body: historySection(in)},
		{title: "Array", body: arraySection(in)},
		{title: "Health score", body: scoreSection(in)},
	}
	const reportIdx, historyIdx = 2, 3
	if in.Decision != nil {
		// Last, so the cuts above keep their indexes.
		secs = append(secs, section{title: "Verdict", lead: decisionLead, body: decisionSection(*in.Decision)})
	}
	out := render(secs)
	if len(out) <= max {
		return out, nil
	}
	over := len(out) - max
	for _, step := range []struct{ idx, min int }{{reportIdx, minReportBytes}, {historyIdx, minHistoryBytes}} {
		if over <= 0 {
			break
		}
		n := len(secs[step.idx].body)
		target := n - over
		if target < step.min {
			target = step.min
		}
		if target < n {
			secs[step.idx].body = clip(secs[step.idx].body, target)
			over -= n - len(secs[step.idx].body)
		}
	}
	out = render(secs)
	if len(out) > max {
		out = clip(out, max)
	}
	return out, nil
}
