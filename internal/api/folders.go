package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/giovi321/panopticon/internal/store"
)

// FolderStore keeps the folders of the Checks and Rules screens and which
// folder each item is in.
type FolderStore interface {
	Folders(screen string) ([]store.Folder, map[string]int64, error)
	CreateFolder(screen string, parentID *int64, name string, now time.Time) (store.Folder, error)
	UpdateFolder(id int64, c store.FolderChange) (store.Folder, error)
	DeleteFolder(id int64) error
	PlaceItems(screen string, refs []string, folderID *int64) error
}

// FolderList is the folders of one screen and its placements, item ref to
// folder id.
type FolderList struct {
	Folders []store.Folder   `json:"folders"`
	Items   map[string]int64 `json:"items"`
}

const foldersOff = "folders are off"

func (s *Server) folderRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/folders", s.foldersList)
	mux.HandleFunc("POST /api/folders", s.folderCreate)
	mux.HandleFunc("PATCH /api/folders/{id}", s.folderPatch)
	mux.HandleFunc("DELETE /api/folders/{id}", s.folderDelete)
	mux.HandleFunc("PUT /api/folders/items", s.folderPlace)
}

// FolderList is the answer of GET /api/folders?screen=...; the MCP tool
// list_folders calls it.
func (s *Server) FolderList(screen string) (any, error) {
	if s.Folders == nil {
		return nil, unavailable(foldersOff)
	}
	folders, items, err := s.Folders.Folders(screen)
	if err != nil {
		return nil, err
	}
	return FolderList{Folders: folders, Items: items}, nil
}

// folderErr answers with the store error's own words, which the screens show.
func folderErr(w http.ResponseWriter, err error) {
	var off unavailableError
	code := http.StatusInternalServerError
	switch {
	case errors.As(err, &off):
		code = http.StatusServiceUnavailable
	case errors.Is(err, store.ErrFolderNotFound):
		code = http.StatusNotFound
	case errors.Is(err, store.ErrFolderNameTaken):
		code = http.StatusConflict
	case errors.Is(err, store.ErrFolderTooDeep), errors.Is(err, store.ErrFolderIntoItself),
		errors.Is(err, store.ErrFolderName), errors.Is(err, store.ErrFolderScreen), errors.Is(err, store.ErrFolderRef):
		code = http.StatusBadRequest
	default:
		slog.Error("folders", "err", err)
	}
	writeJSONCode(w, code, map[string]string{"error": err.Error()})
}

func (s *Server) noFolders(w http.ResponseWriter) bool {
	if s.Folders == nil {
		folderErr(w, unavailable(foldersOff))
		return true
	}
	return false
}

func (s *Server) foldersList(w http.ResponseWriter, r *http.Request) {
	out, err := s.FolderList(r.URL.Query().Get("screen"))
	if err != nil {
		folderErr(w, err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) folderCreate(w http.ResponseWriter, r *http.Request) {
	if s.noFolders(w) {
		return
	}
	var in struct {
		Screen   string `json:"screen"`
		ParentID *int64 `json:"parentId"`
		Name     string `json:"name"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	f, err := s.Folders.CreateFolder(in.Screen, in.ParentID, in.Name, s.Now())
	if err != nil {
		folderErr(w, err)
		return
	}
	writeJSON(w, f)
}

// folderPatch renames, moves and positions a folder. A parentId that is
// absent leaves the parent; null moves the folder to top level.
func (s *Server) folderPatch(w http.ResponseWriter, r *http.Request) {
	if s.noFolders(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Name     *string         `json:"name"`
		ParentID json.RawMessage `json:"parentId"`
		Position *int            `json:"position"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	c := store.FolderChange{Name: in.Name, Position: in.Position}
	if in.ParentID != nil {
		c.Move = true
		if err := json.Unmarshal(in.ParentID, &c.ParentID); err != nil {
			badRequest(w, "body: parentId must be a folder id or null")
			return
		}
	}
	f, err := s.Folders.UpdateFolder(id, c)
	if err != nil {
		folderErr(w, err)
		return
	}
	writeJSON(w, f)
}

func (s *Server) folderDelete(w http.ResponseWriter, r *http.Request) {
	if s.noFolders(w) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.Folders.DeleteFolder(id); err != nil {
		folderErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// folderPlace files items into a folder; a null folderId unfiles them and an
// absent one is refused.
func (s *Server) folderPlace(w http.ResponseWriter, r *http.Request) {
	if s.noFolders(w) {
		return
	}
	var in struct {
		Screen   string          `json:"screen"`
		ItemRefs []string        `json:"itemRefs"`
		FolderID json.RawMessage `json:"folderId"`
	}
	if !decodeBody(w, r, &in) {
		return
	}
	if in.FolderID == nil {
		writeJSONCode(w, http.StatusBadRequest, map[string]string{"error": "folderId is required; null unfiles"})
		return
	}
	var folder *int64
	if err := json.Unmarshal(in.FolderID, &folder); err != nil {
		badRequest(w, "body: folderId must be a folder id or null")
		return
	}
	if err := s.Folders.PlaceItems(in.Screen, in.ItemRefs, folder); err != nil {
		folderErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
