package tracker

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// BackToIndex is the opener line of a note: a link to the index note named
// like the folder that holds the Issues folder (docs in /vault/ops-notes/Issues
// link back to [[ops-notes]]).
func BackToIndex(index string) string { return "[[" + index + "|← Back to index]]" }

// ThreadHeading is the section Panopticon appends to and reads back from.
const ThreadHeading = "## Thread"

// ownLine matches the lines Panopticon writes in the thread.
var ownLine = regexp.MustCompile(`^- \d{4}-\d{2}-\d{2} \d{2}:\d{2} panopticon: `)

var leadingNumber = regexp.MustCompile(`^(\d+)(?:\s|\.md$)`)

// FileName is "<number> <node> <title>.md" made safe for every platform and
// for Obsidian links. The node is left out when the title already starts
// with it, as most issue titles do ("ORION unreachable").
func FileName(number int, node, title string) string {
	name := strings.TrimSpace(title)
	if node != "" && !strings.HasPrefix(strings.ToLower(name), strings.ToLower(node)) {
		name = node + " " + name
	}
	return fmt.Sprintf("%d %s.md", number, Sanitize(name))
}

// Sanitize replaces characters that are not allowed in file names on
// Windows, macOS or Linux, or that break Obsidian links ([]#^|), with
// spaces; collapses runs of spaces; trims dots and spaces at the ends;
// keeps it under 120 bytes.
func Sanitize(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x20 || r == 0x7f:
			b.WriteRune(' ')
		case strings.ContainsRune(`\/:*?"<>|#^[]`, r):
			b.WriteRune(' ')
		case unicode.IsSpace(r):
			b.WriteRune(' ')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	for len(out) > 120 {
		rs := []rune(out)
		out = strings.TrimSpace(string(rs[:len(rs)-1]))
	}
	out = strings.Trim(out, ". ")
	if out == "" {
		out = "issue"
	}
	return out
}

var plainYAML = regexp.MustCompile(`^[A-Za-z0-9(][^:#"'\n{}\[\],&*!|>%@` + "`" + `]*$`)

// yamlScalar writes s as a YAML scalar: plain when that is safe, otherwise
// double-quoted.
func yamlScalar(s string) string {
	if s != "" && plainYAML.MatchString(s) && !strings.HasSuffix(s, " ") && !strings.Contains(s, ": ") {
		switch strings.ToLower(s) {
		case "true", "false", "yes", "no", "null", "on", "off", "~":
		default:
			return s
		}
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(oneLine(s)) + `"`
}

// noteInput is what a new note is built from.
type noteInput struct {
	Index    string
	Number   int
	Title    string
	Host     string
	NodeID   string
	Rule     string
	Value    string
	Priority string
	Opened   time.Time
	Link     string
	IssueID  int64
	IssueRef string
	Thread   []string
	Today    string
	Loc      *time.Location
	// Closed is set when the issue is already resolved at creation.
	Closed string
}

// oneLine collapses every run of white space, including CR, LF, NEL, U+2028
// and U+2029, to one space, so a value cannot start a line of its own in a
// note.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func buildNote(in noteInput) string {
	// Every value is written on one line: a heading or thread line planted
	// through a value would otherwise be read back as the owner's.
	in.Index, in.Title, in.Host, in.NodeID = oneLine(in.Index), oneLine(in.Title), oneLine(in.Host), oneLine(in.NodeID)
	in.Rule, in.Value, in.Priority = oneLine(in.Rule), oneLine(in.Value), oneLine(in.Priority)
	in.Link, in.IssueRef = oneLine(in.Link), oneLine(in.IssueRef)
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "id: %d\n", in.Number)
	fmt.Fprintf(&b, "title: %s\n", yamlScalar(in.Title))
	b.WriteString("hosts:\n")
	fmt.Fprintf(&b, "  - %s\n", yamlScalar(in.Host))
	if in.Closed != "" {
		b.WriteString("status: resolved\n")
	} else {
		b.WriteString("status: open\n")
	}
	fmt.Fprintf(&b, "priority: %s\n", in.Priority)
	fmt.Fprintf(&b, "flagged: %s\n", in.Opened.In(in.Loc).Format("2006-01-02"))
	if in.Closed != "" {
		fmt.Fprintf(&b, "closed: %s\n", in.Closed)
	} else {
		b.WriteString("closed:\n")
	}
	b.WriteString("next_action:\n")
	b.WriteString("related: []\n")
	b.WriteString("verify: live\n")
	b.WriteString("source: panopticon\n")
	fmt.Fprintf(&b, "updated: %s\n", in.Today)
	fmt.Fprintf(&b, "panopticon: %d\n", in.IssueID)
	b.WriteString("---\n\n")
	b.WriteString(BackToIndex(in.Index) + "\n\n")
	fmt.Fprintf(&b, "# #%d %s\n\n", in.Number, in.Title)
	b.WriteString("## Current state\n\n")
	b.WriteString("Opened by Panopticon. The thread below is appended to as the issue changes; add a line there to answer: `snooze 2h`, `snooze 18:30`, `ignore`, `unsnooze`, or a line with `@agent`.\n\n")
	b.WriteString("|Field|Value|\n|---|---|\n")
	node := in.Host
	if in.NodeID != "" && in.NodeID != in.Host {
		node += " (`" + in.NodeID + "`)"
	}
	fmt.Fprintf(&b, "|Node|%s|\n", cell(node))
	fmt.Fprintf(&b, "|Rule|%s|\n", cell(in.Rule))
	fmt.Fprintf(&b, "|Value|%s|\n", cell(in.Value))
	fmt.Fprintf(&b, "|Opened|%s|\n", in.Opened.In(in.Loc).Format("2006-01-02 15:04 MST"))
	link := "issue " + in.IssueRef
	if in.Link != "" {
		link = fmt.Sprintf("[issue %s](%s)", in.IssueRef, in.Link)
	}
	fmt.Fprintf(&b, "|Panopticon|%s|\n\n", link)
	b.WriteString(ThreadHeading + "\n\n")
	for _, l := range in.Thread {
		b.WriteString(oneLine(l) + "\n")
	}
	return b.String()
}

func cell(s string) string {
	if s == "" {
		return "-"
	}
	return strings.ReplaceAll(oneLine(s), "|", `\|`)
}

// splitLines splits a note into lines and reports its line ending.
func splitLines(s string) ([]string, string) {
	nl := "\n"
	if strings.Contains(s, "\r\n") {
		nl = "\r\n"
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Split(s, "\n"), nl
}

// threadBounds returns the index of the "## Thread" heading and the index
// just past the section's last line; head is -1 when there is no heading.
// The thread is the last such heading: the note template puts it after every
// text Panopticon writes from outside data, so a heading planted earlier in
// the body is not the thread.
func threadBounds(lines []string) (head, end int) {
	head = -1
	for i, l := range lines {
		if strings.TrimSpace(l) == ThreadHeading {
			head = i
		}
	}
	if head < 0 {
		return -1, len(lines)
	}
	end = len(lines)
	for i := head + 1; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, "# ") || strings.HasPrefix(t, "## ") {
			end = i
			break
		}
	}
	return head, end
}

// ThreadLines returns the non-blank lines under "## Thread".
func ThreadLines(note string) []string {
	lines, _ := splitLines(note)
	head, end := threadBounds(lines)
	if head < 0 {
		return nil
	}
	var out []string
	for _, l := range lines[head+1 : end] {
		if strings.TrimSpace(l) != "" {
			out = append(out, strings.TrimRight(l, " \t"))
		}
	}
	return out
}

// appendToThread adds the lines that are not in the thread yet at the end of
// the "## Thread" section, adding the heading at the end of the note when it
// is missing. Every other line stays as it is.
func appendToThread(note string, add []string) (string, []string) {
	lines, nl := splitLines(note)
	have := map[string]bool{}
	for _, l := range ThreadLines(note) {
		have[l] = true
	}
	var fresh []string
	for _, a := range add {
		if !have[a] {
			have[a] = true
			fresh = append(fresh, a)
		}
	}
	if len(fresh) == 0 {
		return note, nil
	}
	head, end := threadBounds(lines)
	if head < 0 {
		// Drop trailing blank lines, then add the section.
		for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
			lines = lines[:len(lines)-1]
		}
		lines = append(lines, "", ThreadHeading, "")
		lines = append(lines, fresh...)
		lines = append(lines, "")
		return strings.Join(lines, nl), fresh
	}
	at := head + 1
	for i := end - 1; i > head; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			at = i + 1
			break
		}
	}
	ins := fresh
	if at == head+1 {
		ins = append([]string{""}, fresh...) // blank line under the heading
		if at < len(lines) && strings.TrimSpace(lines[at]) == "" {
			at++
			ins = fresh
		}
	}
	out := make([]string, 0, len(lines)+len(ins)+1)
	out = append(out, lines[:at]...)
	out = append(out, ins...)
	rest := lines[at:]
	if len(rest) > 0 && strings.TrimSpace(rest[0]) != "" {
		out = append(out, "") // keep a blank line before the next heading
	}
	out = append(out, rest...)
	if len(rest) == 0 {
		out = append(out, "")
	}
	return strings.Join(out, nl), fresh
}

// setFrontmatter sets top-level keys in the frontmatter, replacing only the
// value on the key's own line; a missing key is added before the closing
// "---". A key whose value runs over several lines (a list) is not touched.
func setFrontmatter(note string, kv [][2]string) string {
	lines, nl := splitLines(note)
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return note
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return note
	}
	for _, p := range kv {
		key, val := p[0], p[1]
		found := false
		for i := 1; i < end; i++ {
			if strings.HasPrefix(lines[i], key+":") {
				found = true
				if val == "" {
					lines[i] = key + ":"
				} else {
					lines[i] = key + ": " + val
				}
				break
			}
		}
		if !found {
			nlns := key + ":"
			if val != "" {
				nlns += " " + val
			}
			lines = append(lines[:end], append([]string{nlns}, lines[end:]...)...)
			end++
		}
	}
	return strings.Join(lines, nl)
}

// frontmatterValue reads a top-level scalar from the frontmatter.
func frontmatterValue(note, key string) string {
	lines, _ := splitLines(note)
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return ""
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			break
		}
		if strings.HasPrefix(lines[i], key+":") {
			return strings.Trim(strings.TrimSpace(strings.TrimPrefix(lines[i], key+":")), `"'`)
		}
	}
	return ""
}
