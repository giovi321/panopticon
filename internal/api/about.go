package api

import (
	"net/http"
	"time"
)

// about is GET /api/about: the build and storage of this server. It sits
// behind sign-in, unlike /api/health: the commit, build date and database
// size describe the host, and the open endpoint carries no host details.
type about struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"buildDate"`
	Mode      string `json:"mode"`
	StartedAt string `json:"startedAt"`
	// UptimeSeconds counts from StartedAt to the time of the answer.
	UptimeSeconds float64 `json:"uptimeSeconds"`
	// DatabaseBytes and WALBytes are left out when the size is unknown.
	DatabaseBytes *int64 `json:"databaseBytes,omitempty"`
	WALBytes      *int64 `json:"walBytes,omitempty"`
	// DatabaseError is the error of reading the size, if any.
	DatabaseError string `json:"databaseError,omitempty"`
	// Snapshots is false when nightly snapshots are switched off; the
	// snapshot fields are then left out.
	Snapshots         bool   `json:"snapshots"`
	LastSnapshotAt    string `json:"lastSnapshotAt,omitempty"`
	LastSnapshotError string `json:"lastSnapshotError,omitempty"`
	NextSnapshotAt    string `json:"nextSnapshotAt,omitempty"`
}

func orUnknown(v string) string {
	if v == "" {
		return "unknown"
	}
	return v
}

func (s *Server) about(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.About())
}

// About is the answer of GET /api/about; the MCP tool get_about calls it.
func (s *Server) About() any {
	now := s.Now()
	a := about{Version: s.Version, Commit: orUnknown(s.Commit), BuildDate: orUnknown(s.BuildDate), Mode: "live"}
	if a.Version == "" {
		a.Version = "dev"
	}
	if s.Demo {
		a.Mode = "demo"
	}
	if !s.Started.IsZero() {
		a.StartedAt = s.Started.UTC().Format(time.RFC3339)
		a.UptimeSeconds = now.Sub(s.Started).Seconds()
	}
	if s.DatabaseSize != nil {
		if db, wal, err := s.DatabaseSize(); err != nil {
			a.DatabaseError = err.Error()
		} else {
			a.DatabaseBytes, a.WALBytes = &db, &wal
		}
	}
	if s.LastSnapshot != nil && (s.SnapshotsOn == nil || s.SnapshotsOn()) {
		a.Snapshots = true
		at, errText := s.snapshot()
		if !at.IsZero() {
			a.LastSnapshotAt = at.UTC().Format(time.RFC3339)
		}
		a.LastSnapshotError = errText
		if s.NextSnapshot != nil {
			a.NextSnapshotAt = s.NextSnapshot(now).UTC().Format(time.RFC3339)
		}
	}
	return a
}
