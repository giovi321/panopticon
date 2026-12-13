package api_test

import (
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/giovi321/panopticon/internal/api"
	"github.com/giovi321/panopticon/internal/auth"
	"github.com/giovi321/panopticon/internal/config"
)

type aboutBody struct {
	Version           string  `json:"version"`
	Commit            string  `json:"commit"`
	BuildDate         string  `json:"buildDate"`
	Mode              string  `json:"mode"`
	StartedAt         string  `json:"startedAt"`
	UptimeSeconds     float64 `json:"uptimeSeconds"`
	DatabaseBytes     *int64  `json:"databaseBytes"`
	WALBytes          *int64  `json:"walBytes"`
	DatabaseError     string  `json:"databaseError"`
	Snapshots         bool    `json:"snapshots"`
	LastSnapshotAt    string  `json:"lastSnapshotAt"`
	LastSnapshotError string  `json:"lastSnapshotError"`
	NextSnapshotAt    string  `json:"nextSnapshotAt"`
}

const fullSHA = "0123456789abcdef0123456789abcdef01234567"

func TestAboutBuildUptimeAndStorage(t *testing.T) {
	var snapErr error
	r := selfRig(t, nil, func(r *rig, s *api.Server) {
		s.Commit, s.BuildDate, s.Started = fullSHA, "2026-12-08T10:00:00Z", r.now
		s.DatabaseSize = func() (int64, int64, error) { return 48 << 20, 3 << 20, nil }
		s.LastSnapshot = func() (time.Time, error) { return r.now.Add(-time.Hour), snapErr }
		s.NextSnapshot = func(now time.Time) time.Time { return now.Add(2 * time.Hour) }
	})
	r.now = r.now.Add(90 * time.Minute)
	w := r.do("GET", "/api/about", "")
	r.want(w, 200)
	a := decode[aboutBody](t, w)
	if a.Version != "sha-test" || a.Commit != fullSHA || a.BuildDate != "2026-12-08T10:00:00Z" || a.Mode != "live" {
		t.Errorf("build = %+v", a)
	}
	if a.UptimeSeconds != 5400 || a.StartedAt == "" {
		t.Errorf("uptime = %v since %q, want 5400", a.UptimeSeconds, a.StartedAt)
	}
	if a.DatabaseBytes == nil || *a.DatabaseBytes != 48<<20 || a.WALBytes == nil || *a.WALBytes != 3<<20 {
		t.Errorf("database = %v, %v", a.DatabaseBytes, a.WALBytes)
	}
	if !a.Snapshots || a.LastSnapshotAt == "" || a.LastSnapshotError != "" || a.NextSnapshotAt == "" {
		t.Errorf("snapshot = %+v", a)
	}

	snapErr = errors.New("disk full")
	a = decode[aboutBody](t, r.do("GET", "/api/about", ""))
	if a.LastSnapshotError != "disk full" {
		t.Errorf("snapshot error = %q", a.LastSnapshotError)
	}
}

func TestAboutUnknownBuildAndNoSnapshots(t *testing.T) {
	r := selfRig(t, nil, func(r *rig, s *api.Server) {
		s.Version = ""
		s.DatabaseSize = func() (int64, int64, error) { return 0, 0, errors.New("stat panopticon.db: no such file") }
	})
	body := r.do("GET", "/api/about", "").Body.String()
	a := decode[aboutBody](t, r.do("GET", "/api/about", ""))
	if a.Version != "dev" || a.Commit != "unknown" || a.BuildDate != "unknown" {
		t.Errorf("unknown build = %+v", a)
	}
	if a.DatabaseBytes != nil || a.DatabaseError == "" || a.Snapshots || strings.Contains(body, "lastSnapshotAt") {
		t.Errorf("storage = %s", body)
	}
}

// The open health endpoint keeps host details out: commit, build date and
// database size are only in /api/about, which needs a sign-in.
func TestAboutSitsBehindAuthHealthStaysLean(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct horse battery"), bcrypt.MinCost)
	a, err := auth.New(t.Context(), config.Auth{Basic: config.Basic{Users: []config.BasicUser{{Name: "alex", PasswordHash: string(hash)}}}}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	r := selfRig(t, a, func(r *rig, s *api.Server) {
		s.Commit, s.BuildDate, s.Started = fullSHA, "2026-12-08T10:00:00Z", r.now
		s.DatabaseSize = func() (int64, int64, error) { return 1, 0, nil }
	})
	r.want(r.do("GET", "/api/about", ""), 401)
	h := r.do("GET", "/api/health", "")
	r.want(h, 200)
	for _, not := range []string{fullSHA, "buildDate", "databaseBytes", "uptime"} {
		if strings.Contains(h.Body.String(), not) {
			t.Errorf("health carries %s: %s", not, h.Body.String())
		}
	}
}
