package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/giovi321/panopticon/internal/actor"
	"github.com/giovi321/panopticon/internal/storage"
	"github.com/giovi321/panopticon/internal/store"
)

// DataStore is the part of the store the data endpoints use.
type DataStore interface {
	DataStores() ([]store.StoreInfo, error)
	Compact() (store.CompactResult, error)
}

// Housekeeper runs the nightly steps on demand.
type Housekeeper interface {
	// ApplyRetention deletes what the retention of one store allows, now.
	ApplyRetention(id string) (int64, error)
	// SnapshotNow takes a snapshot and returns its file name.
	SnapshotNow() (string, error)
}

func (s *Server) dataRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/data/stores", s.dataStoresList)
	mux.HandleFunc("POST /api/data/stores/{id}/apply-retention", s.dataApplyRetention)
	mux.HandleFunc("POST /api/data/compact", s.dataCompact)
	mux.HandleFunc("POST /api/data/snapshot", s.dataSnapshot)
}

func (s *Server) dataReady(w http.ResponseWriter, needKeeper bool) bool {
	if s.Data == nil || (needKeeper && s.Housekeeping == nil) {
		configError(w, http.StatusServiceUnavailable, "data and retention are off", nil)
		return false
	}
	return true
}

// dataRow is a store with the effective value of its retention key and where
// that value comes from.
type dataRow struct {
	store.StoreInfo
	Retention *configValue `json:"retention,omitempty"`
}

// GET /api/data/stores lists every store with its rows, size, oldest row,
// retention (value and source) and the last retention run since the start.
func (s *Server) dataStoresList(w http.ResponseWriter, r *http.Request) {
	if !s.dataReady(w, false) {
		return
	}
	infos, err := s.Data.DataStores()
	if err != nil {
		slog.Error("data stores", "err", err)
		configError(w, http.StatusInternalServerError, "could not read the stores; see the log", nil)
		return
	}
	out := make([]dataRow, 0, len(infos))
	for _, in := range infos {
		row := dataRow{StoreInfo: in}
		if s.Config != nil && in.RetentionKey != "" {
			if v, ok := s.Config.Get().Values[in.RetentionKey]; ok {
				row.Retention = &configValue{Value: v.Value, Source: v.Source, EnvName: v.EnvName, FilePath: v.FilePath,
					UpdatedAt: v.UpdatedAt, UpdatedBy: v.UpdatedBy, RestartPending: v.RestartPending, Overridden: v.Overridden}
			}
		}
		out = append(out, row)
	}
	writeJSON(w, out)
}

// POST /api/data/stores/{id}/apply-retention runs the nightly deletion for one
// store now and answers {deleted: n}. A store whose retention is 0 deletes
// nothing.
func (s *Server) dataApplyRetention(w http.ResponseWriter, r *http.Request) {
	if !s.dataReady(w, true) {
		return
	}
	id := r.PathValue("id")
	n, err := s.Housekeeping.ApplyRetention(id)
	switch {
	case errors.Is(err, storage.ErrUnknownStore):
		configError(w, http.StatusNotFound, "unknown store", nil)
		return
	case err != nil:
		slog.Error("apply retention", "store", id, "actor", actor.From(r.Context()), "err", err)
		configError(w, http.StatusInternalServerError, "retention failed; see the log", nil)
		return
	}
	slog.Info("data action", "action", "apply-retention", "store", id, "actor", actor.From(r.Context()), "deleted", n)
	writeJSON(w, map[string]int64{"deleted": n})
}

// POST /api/data/compact runs VACUUM; 409 when the free disk space is below
// the size of the database or unknown.
func (s *Server) dataCompact(w http.ResponseWriter, r *http.Request) {
	if !s.dataReady(w, false) {
		return
	}
	res, err := s.Data.Compact()
	var low *store.LowDiskError
	switch {
	case errors.As(err, &low):
		configError(w, http.StatusConflict, low.Error(), nil)
		return
	case errors.Is(err, store.ErrFreeDiskUnknown):
		configError(w, http.StatusConflict, "not compacted: the free disk space could not be read", nil)
		return
	case err != nil:
		slog.Error("compact", "actor", actor.From(r.Context()), "err", err)
		configError(w, http.StatusInternalServerError, "compact failed; see the log", nil)
		return
	}
	slog.Info("data action", "action", "compact", "actor", actor.From(r.Context()), "before", res.Before, "after", res.After)
	writeJSON(w, res)
}

// POST /api/data/snapshot takes a snapshot now; 409 when snapshots are off.
func (s *Server) dataSnapshot(w http.ResponseWriter, r *http.Request) {
	if !s.dataReady(w, true) {
		return
	}
	name, err := s.Housekeeping.SnapshotNow()
	switch {
	case errors.Is(err, storage.ErrSnapshotsOff):
		configError(w, http.StatusConflict, err.Error(), nil)
		return
	case err != nil:
		slog.Error("snapshot now", "actor", actor.From(r.Context()), "err", err)
		configError(w, http.StatusInternalServerError, "snapshot failed; see the log", nil)
		return
	}
	slog.Info("data action", "action", "snapshot", "actor", actor.From(r.Context()), "file", name)
	writeJSON(w, map[string]string{"name": name})
}
