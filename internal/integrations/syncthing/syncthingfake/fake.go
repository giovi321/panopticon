// Package syncthingfake is an invented Syncthing REST API for tests. It
// answers the endpoints the integration reads, checks the X-API-Key header
// on everything except /rest/noauth/health, and counts requests so a test
// can show that only GET is sent.
package syncthingfake

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

// Folder is a folder of the configuration.
type Folder struct {
	ID      string
	Label   string
	Paused  bool
	Devices []string
}

// Device is a device of the configuration.
type Device struct {
	ID     string
	Name   string
	Paused bool
}

// FolderStatus is the answer of /rest/db/status.
type FolderStatus struct {
	State      string
	NeedFiles  int
	NeedBytes  int64
	Errors     int
	PullErrors int
}

// LastFile is the last file a folder received.
type LastFile struct {
	At       time.Time
	Filename string
	Deleted  bool
}

// Fake is a Syncthing daemon.
type Fake struct {
	// Key is the API key a request must carry in X-API-Key.
	Key string

	mu         sync.Mutex
	myID       string
	version    string
	uptime     int
	health     string
	folders    []Folder
	devices    []Device
	status     map[string]FolderStatus
	ferrors    map[string][]string
	lastScan   map[string]time.Time
	lastFile   map[string]LastFile
	lastSeen   map[string]time.Time
	connected  map[string]bool
	completion map[string]float64
	errs       []string
	deny       map[string]int
	calls      map[string]int
	writes     int
}

// New is a healthy daemon with no folders and no peers that accepts one key.
func New(key, myID string) *Fake {
	return &Fake{Key: key, myID: myID, version: "v1.27.12", uptime: 3600, health: "OK",
		status: map[string]FolderStatus{}, ferrors: map[string][]string{}, lastScan: map[string]time.Time{},
		lastFile: map[string]LastFile{}, lastSeen: map[string]time.Time{}, connected: map[string]bool{},
		completion: map[string]float64{}, deny: map[string]int{}, calls: map[string]int{}}
}

func (f *Fake) lock() func() { f.mu.Lock(); return f.mu.Unlock }

// SetFolders replaces the folders of the configuration.
func (f *Fake) SetFolders(l []Folder) { defer f.lock()(); f.folders = l }

// SetDevices replaces the devices of the configuration (the daemon itself
// is among them, as in the real configuration).
func (f *Fake) SetDevices(l []Device) { defer f.lock()(); f.devices = l }

// SetStatus sets the answer of /rest/db/status for a folder.
func (f *Fake) SetStatus(folder string, s FolderStatus) { defer f.lock()(); f.status[folder] = s }

// SetFolderErrors sets the paths /rest/folder/errors lists for a folder.
func (f *Fake) SetFolderErrors(folder string, paths []string) {
	defer f.lock()()
	f.ferrors[folder] = paths
}

// SetLastScan sets /rest/stats/folder lastScan of a folder.
func (f *Fake) SetLastScan(folder string, at time.Time) { defer f.lock()(); f.lastScan[folder] = at }

// SetLastFile sets /rest/stats/folder lastFile of a folder; a zero time is
// what Syncthing reports for a folder that never received a file.
func (f *Fake) SetLastFile(folder string, l LastFile) { defer f.lock()(); f.lastFile[folder] = l }

// SetPeer sets the connection, last seen time and completion of a device.
func (f *Fake) SetPeer(id string, connected bool, lastSeen time.Time, completion float64) {
	defer f.lock()()
	f.connected[id], f.lastSeen[id], f.completion[id] = connected, lastSeen, completion
}

// SetErrors sets the messages of /rest/system/error.
func (f *Fake) SetErrors(l []string) { defer f.lock()(); f.errs = l }

// SetHealth sets the status /rest/noauth/health answers ("OK").
func (f *Fake) SetHealth(s string) { defer f.lock()(); f.health = s }

// Deny answers path with status code; 0 lifts it.
func (f *Fake) Deny(path string, code int) {
	defer f.lock()()
	if code == 0 {
		delete(f.deny, path)
	} else {
		f.deny[path] = code
	}
}

// Calls counts the requests a path has had.
func (f *Fake) Calls(path string) int { defer f.lock()(); return f.calls[path] }

// NonGET counts the requests with a method other than GET.
func (f *Fake) NonGET() int { defer f.lock()(); return f.writes }

// zeroTime is what Syncthing sends for a time that never happened.
var zeroTime = time.Time{}

func stamp(t time.Time) string {
	if t.IsZero() {
		t = zeroTime
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// Handler serves the REST API.
func (f *Fake) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls[r.URL.Path]++
		if r.Method != http.MethodGet {
			f.writes++
			http.Error(w, "read only", http.StatusMethodNotAllowed)
			return
		}
		if code := f.deny[r.URL.Path]; code != 0 {
			http.Error(w, "denied", code)
			return
		}
		out := func(v any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}
		if r.URL.Path == "/rest/noauth/health" {
			out(map[string]string{"status": f.health})
			return
		}
		if r.Header.Get("X-API-Key") != f.Key {
			http.Error(w, "CSRF Error", http.StatusForbidden)
			return
		}
		q := r.URL.Query()
		switch r.URL.Path {
		case "/rest/system/status":
			out(map[string]any{"myID": f.myID, "uptime": f.uptime})
		case "/rest/system/version":
			out(map[string]any{"version": f.version, "os": "linux"})
		case "/rest/system/error":
			rows := []map[string]string{}
			for _, m := range f.errs {
				rows = append(rows, map[string]string{"when": "2026-12-01T10:00:00Z", "message": m})
			}
			if len(rows) == 0 {
				out(map[string]any{"errors": nil})
				return
			}
			out(map[string]any{"errors": rows})
		case "/rest/config/folders":
			rows := []map[string]any{}
			for _, fo := range f.folders {
				ds := []map[string]string{}
				for _, d := range fo.Devices {
					ds = append(ds, map[string]string{"deviceID": d})
				}
				rows = append(rows, map[string]any{"id": fo.ID, "label": fo.Label, "paused": fo.Paused, "devices": ds})
			}
			out(rows)
		case "/rest/config/devices":
			rows := []map[string]any{}
			for _, d := range f.devices {
				rows = append(rows, map[string]any{"deviceID": d.ID, "name": d.Name, "paused": d.Paused})
			}
			out(rows)
		case "/rest/db/status":
			s, ok := f.status[q.Get("folder")]
			if !ok {
				http.Error(w, "no such folder", http.StatusNotFound)
				return
			}
			out(map[string]any{"state": s.State, "needFiles": s.NeedFiles, "needBytes": s.NeedBytes, "errors": s.Errors, "pullErrors": s.PullErrors})
		case "/rest/folder/errors":
			rows := []map[string]string{}
			for _, p := range f.ferrors[q.Get("folder")] {
				rows = append(rows, map[string]string{"path": p, "error": "permission denied"})
			}
			out(map[string]any{"folder": q.Get("folder"), "errors": rows, "page": 1, "perpage": 100})
		case "/rest/stats/folder":
			m := map[string]any{}
			for _, fo := range f.folders {
				lf := f.lastFile[fo.ID]
				m[fo.ID] = map[string]any{"lastScan": stamp(f.lastScan[fo.ID]),
					"lastFile": map[string]any{"at": stamp(lf.At), "filename": lf.Filename, "deleted": lf.Deleted}}
			}
			out(m)
		case "/rest/stats/device":
			m := map[string]any{}
			for _, d := range f.devices {
				m[d.ID] = map[string]any{"lastSeen": stamp(f.lastSeen[d.ID]), "lastConnectionDurationS": 0}
			}
			out(m)
		case "/rest/system/connections":
			m := map[string]any{}
			for _, d := range f.devices {
				m[d.ID] = map[string]any{"connected": f.connected[d.ID], "paused": d.Paused}
			}
			out(map[string]any{"connections": m, "total": map[string]any{}})
		case "/rest/db/completion":
			out(map[string]any{"completion": f.completion[q.Get("device")], "globalBytes": 1000, "needBytes": 0})
		default:
			http.NotFound(w, r)
		}
	})
}
