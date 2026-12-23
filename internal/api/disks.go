package api

import (
	"net/http"
	"time"

	"github.com/giovi321/panopticon/internal/disklayout"
	"github.com/giovi321/panopticon/internal/diskretire"
	"github.com/giovi321/panopticon/internal/disks"
	"github.com/giovi321/panopticon/internal/store"
)

// diskLastTest is the newest self-test of a disk, whatever its result.
type diskLastTest struct {
	Type   string    `json:"type"`
	Result string    `json:"result"`
	At     time.Time `json:"at"`
}

// diskView is a disk with its SMART verdict: the verdict of the newest
// finished review, when it was made, and the newest test.
type diskView struct {
	disks.Row
	Verdict   string        `json:"verdict,omitempty"`
	VerdictAt *time.Time    `json:"verdict_at,omitempty"`
	LastTest  *diskLastTest `json:"last_test,omitempty"`
	// SmartTests is set when the host's agent can run self-tests.
	SmartTests bool `json:"smartTests"`
	// Label names the disk serial first: "SER0001 (sda)", or
	// "SER0001 (was sda)" while it is silent.
	Label string `json:"label"`
	// Silent is set when the host is up but the disk has sent nothing for
	// longer than the host's stale time: it was probably removed, and its
	// device name may already belong to another disk.
	Silent bool `json:"silent,omitempty"`
	// Replaces lists the disks retired with this one named as their
	// replacement, newest first.
	Replaces []replacedDisk `json:"replaces,omitempty"`
}

// replacedDisk is a retired disk this disk replaced.
type replacedDisk struct {
	Component string    `json:"component"`
	Serial    string    `json:"serial"`
	Device    string    `json:"device"`
	RetiredAt time.Time `json:"retiredAt"`
}

// retiredView is a retirement with the retired disk's label, as
// GET /api/disks/retired lists it.
type retiredView struct {
	store.DiskRetirement
	Label string `json:"label"`
}

// virtualDiskView is a virtual disk: identity, size and what sits on it,
// and "virtual": true. It has no score, temperature, verdict or test field.
type virtualDiskView struct {
	disks.VirtualRow
	Label  string `json:"label"`
	Silent bool   `json:"silent,omitempty"`
}

// GET /api/disks lists the physical disks of every host, worst score first,
// then the virtual ones (virtual: true) by host and name;
// ?host=<node id> lists one host's. The rows are read from the host's disk
// items (component disk-<serial slug>) and scored on the spot with the same
// function that writes the derived item <component>/disk_health_score, so
// the two cannot differ.
func (s *Server) disks(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.diskViews(r.URL.Query().Get("host")))
}

// Disks is the answer of GET /api/disks, limited to one host when host is
// set; the MCP tool list_disks calls it.
func (s *Server) Disks(host string) any { return s.diskViews(host) }

func (s *Server) diskViews(host string) []any {
	rows := disks.Collect(s.State, host)
	var replaces map[diskretire.NodeDisk][]store.DiskRetirement
	if s.Retire != nil {
		replaces, _ = s.Retire.Replaces(host)
	}
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	if s.Storage != nil {
		chains := s.Storage.ChainsAll()
		for i := range rows {
			rows[i].Chains = chains(rows[i].Host, rows[i].ID)
			rows[i].Holds = disklayout.HoldsText(rows[i].Chains)
		}
	}
	views := make([]diskView, len(rows))
	out := views
	for i, d := range rows {
		out[i] = diskView{Row: d}
		out[i].Silent = d.HostState == "up" && !d.Seen.IsZero() && now.Sub(d.Seen) > s.State.StaleAfterFor(d.Host)
		out[i].Label = disks.Label(d.Serial, disks.Device(d.Name), out[i].Silent)
		for _, r := range replaces[diskretire.NodeDisk{Node: d.Host, Component: d.ID}] {
			out[i].Replaces = append(out[i].Replaces, replacedDisk{Component: r.Component, Serial: r.Serial, Device: r.Device, RetiredAt: r.RetiredAt})
		}
		if ag, ok := s.State.Agent(d.Host); ok {
			out[i].SmartTests = ag.HasSmartTests()
		}
		if s.Smart != nil {
			s.addVerdict(&out[i])
		}
	}
	all := make([]any, 0, len(views))
	for _, v := range views {
		all = append(all, v)
	}
	for _, v := range disks.CollectVirtual(s.State, host) {
		vv := virtualDiskView{VirtualRow: v}
		if s.Storage != nil {
			vv.Chains = s.Storage.ChainsAll()(v.Host, v.ID)
			vv.Holds = disklayout.HoldsText(vv.Chains)
		}
		vv.Silent = v.HostState == "up" && !v.Seen.IsZero() && now.Sub(v.Seen) > s.State.StaleAfterFor(v.Host)
		vv.Label = disks.Label(v.Serial, disks.Device(v.Name), vv.Silent)
		all = append(all, vv)
	}
	return all
}

// addVerdict fills the SMART fields of a disk; a store error leaves them
// out rather than failing the list.
func (s *Server) addVerdict(d *diskView) {
	if revs, err := s.Smart.SmartReviews(d.ID, 50); err == nil {
		for _, rv := range revs {
			if rv.State == "done" && rv.Verdict != "" {
				d.Verdict, d.VerdictAt = rv.Verdict, optTime(rv.FinishedAt)
				break
			}
		}
	}
	if tests, err := s.Smart.SmartTests(store.SmartTestFilter{Node: d.Host, Component: d.ID, Limit: 1}); err == nil && len(tests) > 0 {
		t := tests[0]
		d.LastTest = &diskLastTest{Type: t.Type, Result: t.Result, At: t.EndedAt}
	}
}

// GET /api/disks/retired lists the disks marked removed, newest first;
// ?host=<node id> lists one host's. A disk that reported again after its
// retirement is listed with returnedAt.
func (s *Server) disksRetired(w http.ResponseWriter, r *http.Request) {
	if s.Retire == nil {
		writeJSON(w, []retiredView{})
		return
	}
	list, err := s.Retire.List(r.URL.Query().Get("host"))
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]retiredView, len(list))
	for i, x := range list {
		out[i] = retiredView{DiskRetirement: x, Label: disks.Label(x.Serial, x.Device, x.ReturnedAt.IsZero())}
	}
	writeJSON(w, out)
}

type retireBody struct {
	ReplacedBy string `json:"replacedBy"`
	Note       string `json:"note"`
	// Host is needed only for a component on more than one host.
	Host string `json:"host"`
}

// POST /api/disks/{component}/retire marks a disk removed: its items are
// retired at once, its open and snoozed issues resolve with a note, and the
// retirement is kept with the replacement disk, if one is named. Admin only.
func (s *Server) diskRetire(w http.ResponseWriter, r *http.Request) {
	var in retireBody
	if r.ContentLength != 0 && !decodeBody(w, r, &in) {
		return
	}
	res, err := s.RetireDisk(r.PathValue("component"), in.Host, in.ReplacedBy, in.Note, who(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, res)
}

// RetireDisk is POST /api/disks/{component}/retire; the MCP tool retire_disk
// calls it.
func (s *Server) RetireDisk(component, host, replacedBy, note, by string) (diskretire.Result, error) {
	if s.Retire == nil {
		return diskretire.Result{}, unavailable("disk retirement is off")
	}
	return s.Retire.Retire(diskretire.Request{Component: component, Host: host, ReplacedBy: replacedBy, Note: note, By: by})
}
