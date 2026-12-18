// Package tracker keeps the vault issue notes (PLAN A7): one note per
// tracked issue in ops-notes/Issues, appended to on every
// event, and read back for decisions the operator writes under "## Thread".
package tracker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	_ "time/tzdata" // the runtime image has no zoneinfo

	"github.com/giovi321/panopticon/internal/channels"
	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
)

// Note is the note file of a tracked issue.
type Note struct {
	IssueID int64
	Number  int
	File    string
	// First is the issue the note was created for; its id is in the
	// note's frontmatter (panopticon:).
	First int64
	// Latest is the newest issue sharing the file (a reopen).
	Latest int64
}

// Line is a thread line Panopticon wrote (Own) or read back and consumed.
type Line struct {
	Key  string
	Own  bool
	Seq  int64
	Text string
}

// NoteRef is a note to read back, with the issue decisions apply to.
type NoteRef struct {
	File     string
	IssueID  int64
	State    string
	Resolved time.Time
}

// Reservation is an issue number held for a caller until it expires.
type Reservation struct {
	Number     int       `json:"number"`
	Actor      string    `json:"actor"`
	ReservedAt time.Time `json:"reservedAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
}

// MaxSeen bounds the seen number of a reservation request.
const MaxSeen = 999999999

// ReserveFor is how long a reservation lasts.
const ReserveFor = time.Hour

// Store keeps which issue has which note and which lines were handled.
type Store interface {
	NoteOf(issueID int64) (Note, bool, error)
	SetNote(issueID int64, number int, file string) error
	RenameNote(oldFile, newFile string) error
	Notes() ([]NoteRef, error)
	Lines(file string) ([]Line, error)
	AddLines(file string, ls []Line) error
	Reserve(r Reservation) error
	Reservations(now time.Time) ([]Reservation, error)         // not expired, by number
	EndReservations(numbers []int, now time.Time) (int, error) // deletes those numbers and every expired one
	OwnNotes() ([]Note, error)                                 // one per file, every age, First and Latest set
	Renumber(oldFile, newFile string, number int) error        // vault_notes number and file, vault_lines file, in one transaction
	StatusWritten(file string) (string, error)
	SetStatusWritten(file, status string) error // every row of the file
	MetaDone(key string) (bool, error)
	SetMeta(key, value string) error
}

// Decider applies decisions read back from a note. The engine implements it.
type Decider interface {
	Decide(id int64, kind string, until time.Time, who string) (engine.Issue, error)
	AddNote(id int64, kind, who, text string) error
}

// Who is the actor of decisions and events read back from the vault.
const Who = "vault"

// Vault is the vault channel and the read-back poller.
type Vault struct {
	Dir     string
	Loc     *time.Location
	Store   Store
	Decider Decider
	Now     func() time.Time
	Log     *slog.Logger
	// PublicURL is the base of the links in the notes (public_url).
	PublicURL string
	// Nodes lists the map's nodes, for the vault's host naming (display.go).
	Nodes func() []state.Node
	// PollEvery is the read-back interval (60 s). Set it before Run;
	// SetPollEvery changes it later.
	PollEvery time.Duration
	// RecentFor bounds read-back to notes whose latest issue is open or
	// resolved within this time (30 days).
	RecentFor time.Duration

	mu     sync.Mutex // one writer at a time in this process
	smu    sync.Mutex
	status string
	reason string
	poke   chan struct{}
	// livePoll is the interval SetPollEvery set; retick tells Run.
	livePoll atomic.Int64
	retick   chan struct{}

	nmu      sync.Mutex
	docNames map[string]string // lower-case note name to its name, no .md
}

func New(dir string, loc *time.Location, store Store, dec Decider, now func() time.Time, log *slog.Logger) *Vault {
	if log == nil {
		log = slog.Default()
	}
	if loc == nil {
		loc = time.UTC
	}
	return &Vault{Dir: dir, Loc: loc, Store: store, Decider: dec, Now: now, Log: log,
		PollEvery: time.Minute, RecentFor: 30 * 24 * time.Hour, poke: make(chan struct{}, 1), retick: make(chan struct{}, 1), status: "unknown"}
}

func (v *Vault) TrackedOnly() bool { return true }

// Status is "ok" or "unavailable" as of the last check.
func (v *Vault) Status() string {
	v.smu.Lock()
	defer v.smu.Unlock()
	return v.status
}

// Reason says why the vault is unavailable.
func (v *Vault) Reason() string {
	v.smu.Lock()
	defer v.smu.Unlock()
	return v.reason
}

func (v *Vault) setStatus(err error) {
	v.smu.Lock()
	defer v.smu.Unlock()
	if err == nil {
		v.status, v.reason = "ok", ""
		return
	}
	if v.status != "unavailable" || v.reason != err.Error() {
		v.Log.Warn("vault unavailable", "dir", v.Dir, "err", err)
	}
	v.status, v.reason = "unavailable", err.Error()
}

// Check verifies that the issues directory exists and is writable.
func (v *Vault) Check() error {
	err := func() error {
		fi, err := os.Stat(v.Dir)
		if err != nil {
			return fmt.Errorf("issues directory: %w", err)
		}
		if !fi.IsDir() {
			return fmt.Errorf("issues directory %s is not a directory", v.Dir)
		}
		f, err := os.CreateTemp(v.Dir, ".panopticon-check-*.tmp~")
		if err != nil {
			return fmt.Errorf("issues directory not writable: %w", err)
		}
		name := f.Name()
		f.Close()
		return os.Remove(name)
	}()
	v.setStatus(err)
	return err
}

func (v *Vault) today() string { return v.Now().In(v.Loc).Format("2006-01-02") }

// threadLine is one dated line Panopticon writes.
func (v *Vault) threadLine(at time.Time, text string) string {
	text = strings.Join(strings.Fields(v.displayText(text)), " ")
	return fmt.Sprintf("- %s panopticon: %s", at.In(v.Loc).Format("2006-01-02 15:04"), text)
}

// eventText is what the thread says for an event.
func eventText(ev channels.Event) string {
	switch ev.Kind {
	case engine.EvDecision:
		switch ev.Who {
		case Who:
			return "applied: " + ev.Text
		case "me":
			return "decision in Panopticon: " + ev.Text
		}
		return ev.Text
	case engine.EvTriageRequested:
		if ev.Who == Who {
			return "triage requested"
		}
		return "triage requested by " + ev.Who + ": " + ev.Text
	case engine.EvAgentNote:
		return "agent (" + ev.Who + "): " + ev.Text
	case engine.EvReported:
		return "reported: " + ev.Text
	}
	return ev.Text
}

// closedDate is the resolution date of a resolved issue, or "".
func (v *Vault) closedDate(p engine.Issue) string {
	if p.State != engine.StateResolved || p.Resolved.IsZero() {
		return ""
	}
	return p.Resolved.In(v.Loc).Format("2006-01-02")
}

func priority(sev string) string {
	if sev == engine.SevCritical {
		return "high"
	}
	return "normal"
}

// Send implements channels.Channel.
func (v *Vault) Send(ctx context.Context, d channels.Delivery) error {
	if err := v.Check(); err != nil {
		return err
	}
	switch d.Kind {
	case channels.KindTest:
		return nil
	case channels.KindTracked:
		err := v.track(d)
		v.Poke()
		return err
	}
	n, ok, err := v.Store.NoteOf(d.Issue.ID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("issue %d has no note yet", d.Issue.ID)
	}
	if ev := d.Event; ev.Who == Who && ev.Kind != engine.EvDecision && ev.Kind != engine.EvTriageRequested {
		return nil // read back from the note itself; already there
	}
	fm := [][2]string{{"updated", v.today()}}
	if (d.Kind == engine.EvRecovered || d.Kind == engine.EvClosed) && d.Issue.State == engine.StateResolved && n.Latest == d.Issue.ID {
		fm = append(fm, [2]string{"status", "resolved"}, [2]string{"closed", v.today()})
	}
	err = v.write(n, []string{v.threadLine(d.Event.At, eventText(d.Event))}, fm)
	v.Poke()
	return err
}

// track starts the note of an issue, or appends to the note of the issue
// it reopens.
func (v *Vault) track(d channels.Delivery) error {
	if n, ok, err := v.Store.NoteOf(d.Issue.ID); err != nil {
		return err
	} else if ok {
		// Created before, but the delivery was not recorded: make sure the
		// thread is complete and stop.
		return v.write(n, v.threadOf(d), nil)
	}
	if d.ReopenOf != 0 {
		prev, ok, err := v.Store.NoteOf(d.ReopenOf)
		if err != nil {
			return err
		}
		if ok {
			if _, err := v.locate(&prev); err == nil {
				if err := v.Store.SetNote(d.Issue.ID, prev.Number, prev.File); err != nil {
					return err
				}
				prev.Latest = d.Issue.ID
				v.announce(d.Issue.ID, fmt.Sprintf("Vault note #%d (reopen of %s)", prev.Number, engine.LocalRef(d.ReopenOf)))
				lines := append([]string{v.threadLine(d.Issue.Opened, fmt.Sprintf("reopened as issue %s within 24 h", d.Issue.Ref))}, v.threadOf(d)...)
				fm := [][2]string{{"status", "open"}, {"closed", ""}, {"updated", v.today()}}
				if c := v.closedDate(d.Issue); c != "" {
					fm = [][2]string{{"status", "resolved"}, {"closed", c}, {"updated", v.today()}}
				}
				return v.write(prev, lines, fm)
			}
		}
	}
	return v.create(d)
}

// announce adds the noted event to an issue. The note exists, so a failure
// is logged and does not fail the delivery.
func (v *Vault) announce(id int64, text string) {
	if err := v.Decider.AddNote(id, engine.EvNoted, Who, text); err != nil {
		v.Log.Warn("noted event not added", "issue", id, "err", err)
	}
}

func (v *Vault) threadOf(d channels.Delivery) []string {
	var out []string
	for _, ev := range d.Thread {
		if ev.Who == Who && ev.Kind != engine.EvDecision && ev.Kind != engine.EvTriageRequested {
			continue
		}
		out = append(out, v.threadLine(ev.At, eventText(ev)))
	}
	return out
}

func valueOf(p engine.Issue, thread []channels.Event) string {
	for _, ev := range thread {
		if ev.Kind == engine.EvRaised {
			return strings.TrimPrefix(ev.Text, "Raised: ")
		}
	}
	return p.Title
}

// numbers lists the leading numbers of the files in the directory.
func (v *Vault) numbers() ([]int, error) {
	ents, err := os.ReadDir(v.Dir)
	if err != nil {
		return nil, err
	}
	var out []int
	for _, e := range ents {
		if m := leadingNumber.FindStringSubmatch(e.Name()); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil {
				out = append(out, n)
			}
		}
	}
	return out, nil
}

// highest is the largest leading number among the files in the directory.
func (v *Vault) highest() (int, error) {
	ns, err := v.numbers()
	if err != nil {
		return 0, err
	}
	max := 0
	for _, n := range ns {
		if n > max {
			max = n
		}
	}
	return max, nil
}

// nextNumber is one more than the highest of the files in the directory, the
// reservations not yet expired (by the vault's clock) and extra. The caller
// holds dirLock.
func (v *Vault) nextNumber(extra int) (int, error) {
	max, err := v.highest()
	if err != nil {
		return 0, err
	}
	rs, err := v.Store.Reservations(v.Now())
	if err != nil {
		return 0, err
	}
	for _, r := range rs {
		if r.Number > max {
			max = r.Number
		}
	}
	if extra > max {
		max = extra
	}
	return max + 1, nil
}

// others lists files other than self whose leading number is n.
func (v *Vault) others(n int, self string) ([]string, error) {
	ents, err := os.ReadDir(v.Dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		if e.Name() == self {
			continue
		}
		if m := leadingNumber.FindStringSubmatch(e.Name()); m != nil {
			if k, _ := strconv.Atoi(m[1]); k == n {
				out = append(out, e.Name())
			}
		}
	}
	return out, nil
}

const lockName = ".panopticon.lock~"

// dirLock serialises note creation across processes sharing the directory.
// A lock older than 30 s is taken over: its holder died.
func (v *Vault) dirLock() (func(), error) {
	p := filepath.Join(v.Dir, lockName)
	for i := 0; ; i++ {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			fmt.Fprintf(f, "%d\n", os.Getpid())
			f.Close()
			return func() { os.Remove(p) }, nil
		}
		// On Windows a lock file whose delete is still pending answers
		// access denied, not exists. Treat both as locked; a real permission
		// problem keeps failing and surfaces after the retries below.
		denied := errors.Is(err, fs.ErrPermission) && runtime.GOOS == "windows"
		if !errors.Is(err, fs.ErrExist) && !denied {
			return nil, err
		}
		if fi, serr := os.Stat(p); serr == nil && time.Since(fi.ModTime()) > 30*time.Second {
			if os.Remove(p) == nil {
				continue
			}
			// Could not take the stale lock over: count it as a retry below.
		}
		if i > 500 {
			if denied {
				return nil, err
			}
			return nil, fmt.Errorf("issues directory locked by another writer (%s)", lockName)
		}
		time.Sleep(20 * time.Millisecond) // waiting on another process, not a business delay
	}
}

// create writes a new note under the next free number. Under the lock it
// takes the highest number plus one, writes the file, and checks again
// that no other file took the same number meanwhile (Obsidian or another
// writer); if one did, it removes its own file and tries the next number.
func (v *Vault) create(d channels.Delivery) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	unlock, err := v.dirLock()
	if err != nil {
		return err
	}
	defer unlock()
	p := d.Issue
	ref := p.Root
	if ref == "" {
		ref = p.Node
	}
	host := v.Display(ref)
	thread := v.threadOf(d)
	for try := 0; try < 20; try++ {
		n, err := v.nextNumber(0)
		if err != nil {
			return err
		}
		name := FileName(n, host, titleFor(p.Title, ref, host))
		path := filepath.Join(v.Dir, name)
		if _, err := os.Stat(path); err == nil {
			continue
		}
		title := p.Title
		title = titleFor(title, ref, host)
		if !strings.HasPrefix(strings.ToLower(title), strings.ToLower(host)) {
			title = host + " " + title
		}
		body := buildNote(noteInput{Index: filepath.Base(filepath.Dir(v.Dir)), Number: n, Title: title, Host: host, NodeID: p.Node, Rule: d.Rule,
			Value: valueOf(p, d.Thread), Priority: priority(p.Severity), Opened: p.Opened, Link: channels.IssueLink(v.PublicURL, engine.RefOf(p.ID, n)),
			IssueID: p.ID, IssueRef: engine.RefOf(p.ID, n), Thread: thread, Today: v.today(), Loc: v.Loc, Closed: v.closedDate(p)})
		if err := writeAtomic(path, []byte(body)); err != nil {
			return err
		}
		clash, err := v.others(n, name)
		if err != nil {
			return err
		}
		if len(clash) > 0 {
			v.Log.Warn("issue number taken meanwhile, trying the next", "number", n, "by", clash)
			os.Remove(path)
			continue
		}
		if err := v.Store.SetNote(p.ID, n, name); err != nil {
			return err
		}
		// Announce now: a retry after a later failure finds the note recorded
		// and takes the append path in track, so it does not announce again.
		v.announce(p.ID, fmt.Sprintf("Vault note #%d: %s", n, name))
		status := "open"
		if v.closedDate(p) != "" {
			status = "resolved"
		}
		if err := v.Store.SetStatusWritten(name, status); err != nil {
			return err
		}
		if err := v.recordOwn(name, thread); err != nil {
			return err
		}
		return nil
	}
	return fmt.Errorf("no free issue number after 20 tries")
}

// isOwn reports whether the file content is the note Panopticon created: its
// panopticon key names the note's first issue.
func isOwn(note string, n *Note) bool {
	return frontmatterValue(note, "panopticon") == strconv.FormatInt(n.First, 10)
}

func notOwn(n *Note) error {
	return channels.Permanent(fmt.Errorf("%s is not a note Panopticon created", n.File))
}

// locate finds the note file, following a rename by the frontmatter
// "panopticon: <first issue id>".
func (v *Vault) locate(n *Note) (string, error) {
	path := filepath.Join(v.Dir, n.File)
	if raw, err := os.ReadFile(path); err == nil && isOwn(string(raw), n) {
		return path, nil
	}
	ents, err := os.ReadDir(v.Dir)
	if err != nil {
		return "", err
	}
	want := strconv.FormatInt(n.First, 10)
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") || e.Name() == n.File {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(v.Dir, e.Name()))
		if err != nil {
			continue
		}
		if frontmatterValue(string(raw), "panopticon") == want {
			if err := v.Store.RenameNote(n.File, e.Name()); err != nil {
				return "", err
			}
			v.Log.Info("issue note renamed", "from", n.File, "to", e.Name())
			n.File = e.Name()
			return filepath.Join(v.Dir, e.Name()), nil
		}
	}
	return "", channels.Permanent(fmt.Errorf("note %s is gone", n.File))
}

// write re-reads the note, appends the lines that are not there yet to
// "## Thread", sets the frontmatter keys, and replaces the file atomically.
func (v *Vault) write(n Note, lines []string, fm [][2]string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	path, err := v.locate(&n)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	note := string(raw)
	if !isOwn(note, &n) {
		return notOwn(&n)
	}
	fm, status, err := v.guardStatus(n.File, note, fm)
	if err != nil {
		return err
	}
	out, fresh := appendToThread(note, lines)
	if len(fm) > 0 && (len(fresh) > 0 || needsFrontmatter(out, fm)) {
		out = setFrontmatter(out, fm)
	}
	if out != note {
		if err := writeAtomic(path, []byte(out)); err != nil {
			return err
		}
	}
	if status != "" {
		if err := v.Store.SetStatusWritten(n.File, status); err != nil {
			return err
		}
	}
	return v.recordOwn(n.File, lines)
}

// guardStatus drops "status" and "closed" from the frontmatter to write when
// the note's status is not what Panopticon wrote last (the owner changed it,
// or an editor put an older copy back). A note with nothing recorded is
// written only when it holds open or resolved. It returns the status that
// will be written, "" when none.
func (v *Vault) guardStatus(file, note string, fm [][2]string) ([][2]string, string, error) {
	want, has := "", false
	for _, kv := range fm {
		if kv[0] == "status" {
			want, has = kv[1], true
		}
	}
	if !has {
		return fm, "", nil
	}
	written, err := v.Store.StatusWritten(file)
	if err != nil {
		return nil, "", err
	}
	cur := frontmatterValue(note, "status")
	if cur == want && written != want {
		// Already the target value: record it, write nothing (resyncs after
		// an editor put a value back, never overwrites an owner's value).
		return dropStatus(fm), want, nil
	}
	if (written != "" && cur == written) || (written == "" && (cur == "open" || cur == "resolved")) {
		return fm, want, nil
	}
	return dropStatus(fm), "", nil
}

func dropStatus(fm [][2]string) [][2]string {
	var keep [][2]string
	for _, kv := range fm {
		if kv[0] != "status" && kv[0] != "closed" {
			keep = append(keep, kv)
		}
	}
	return keep
}

// ReadFields reads the note's status, priority and next_action now. It
// reports false when the issue has no note or its file is gone.
func (v *Vault) ReadFields(issueID int64) (NoteFields, bool, error) {
	n, ok, err := v.Store.NoteOf(issueID)
	if err != nil || !ok {
		return NoteFields{}, false, err
	}
	v.mu.Lock()
	path, err := v.locate(&n)
	v.mu.Unlock()
	if err != nil {
		return NoteFields{}, false, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return NoteFields{}, false, nil
		}
		return NoteFields{}, false, err
	}
	return readFields(string(raw)), true, nil
}

func needsFrontmatter(note string, fm [][2]string) bool {
	for _, kv := range fm {
		if kv[0] == "updated" {
			continue
		}
		if frontmatterValue(note, kv[0]) != kv[1] {
			return true
		}
	}
	return false
}

// recordOwn remembers the lines Panopticon wrote to a note.
func (v *Vault) recordOwn(file string, lines []string) error {
	if len(lines) == 0 {
		return nil
	}
	have, err := v.Store.Lines(file)
	if err != nil {
		return err
	}
	known := map[string]bool{}
	var seq int64
	for _, l := range have {
		known[l.Key] = true
		if l.Seq > seq {
			seq = l.Seq
		}
	}
	var add []Line
	for _, l := range lines {
		k := "own:" + hash(l)
		if known[k] {
			continue
		}
		known[k] = true
		seq++
		add = append(add, Line{Key: k, Own: true, Seq: seq, Text: l})
	}
	return v.Store.AddLines(file, add)
}

func hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:12])
}

// writeAtomic writes to a temporary file in the same directory and renames
// it over the target. The temporary name ends in "~", which Nextcloud's sync
// client skips.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".panopticon-*.md~")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// Poke asks the poller to read the notes back soon.
func (v *Vault) Poke() {
	select {
	case v.poke <- struct{}{}:
	default:
	}
}

// Run reads the notes back every PollEvery and after each own write.
func (v *Vault) Run(ctx context.Context) {
	t := time.NewTicker(v.Interval())
	defer t.Stop()
	for {
		if err := v.Poll(); err != nil {
			v.Log.Warn("vault read-back", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-v.poke:
		case <-v.retick:
			t.Reset(v.Interval())
		}
	}
}

// Interval is the read-back interval in force.
func (v *Vault) Interval() time.Duration {
	if d := time.Duration(v.livePoll.Load()); d > 0 {
		return d
	}
	return v.PollEvery
}

// SetPollEvery changes the read-back interval of the running loop; a value of
// 0 or less keeps the one in force.
func (v *Vault) SetPollEvery(d time.Duration) {
	if d <= 0 {
		return
	}
	v.livePoll.Store(int64(d))
	select {
	case v.retick <- struct{}{}:
	default:
	}
}

// titleFor swaps a leading node reference of an issue title for the vault
// name.
func titleFor(title, ref, host string) string {
	if ref != "" && len(title) >= len(ref) && strings.EqualFold(title[:len(ref)], ref) {
		return host + title[len(ref):]
	}
	return title
}
