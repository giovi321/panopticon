package store

import (
	"cmp"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits of the folders on the Checks and Rules screens.
const (
	FolderMaxDepth = 6
	FolderNameMax  = 80
	FolderRefsMax  = 500
)

// Folder is one folder of a screen; a nil ParentID is the top level.
type Folder struct {
	ID       int64  `json:"id"`
	Screen   string `json:"-"`
	ParentID *int64 `json:"parentId"`
	Name     string `json:"name"`
	Position int    `json:"position"`
}

// The folder errors read as the screens show them.
var (
	ErrFolderNotFound   = errors.New("folder not found")
	ErrFolderNameTaken  = errors.New("a folder with that name is already in this folder")
	ErrFolderTooDeep    = errors.New("folders nest at most 6 levels deep")
	ErrFolderIntoItself = errors.New("a folder cannot move into itself or into a folder inside it")
	ErrFolderName       = errors.New("a folder name is 1 to 80 characters")
	ErrFolderScreen     = errors.New("screen must be checks or rules")
	ErrFolderRef        = errors.New("item refs: give 1 to 500, each a check node/id or a rule id")
)

// ValidScreen reports whether screen has folders.
func ValidScreen(screen string) bool { return screen == "checks" || screen == "rules" }

// Folders lists the folders of a screen by name (case-insensitive) and the
// placements, item ref to folder id.
func (s *Store) Folders(screen string) ([]Folder, map[string]int64, error) {
	if !ValidScreen(screen) {
		return nil, nil, ErrFolderScreen
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	folders, err := screenFolders(tx, screen)
	if err != nil {
		return nil, nil, err
	}
	rows, err := tx.Query(`SELECT item_ref, folder_id FROM folder_items WHERE screen = ?`, screen)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items := map[string]int64{}
	for rows.Next() {
		var ref string
		var id int64
		if err := rows.Scan(&ref, &id); err != nil {
			return nil, nil, err
		}
		items[ref] = id
	}
	return folders, items, rows.Err()
}

// CreateFolder adds a folder under parentID (nil: top level).
func (s *Store) CreateFolder(screen string, parentID *int64, name string, now time.Time) (Folder, error) {
	if !ValidScreen(screen) {
		return Folder{}, ErrFolderScreen
	}
	name, err := folderName(name)
	if err != nil {
		return Folder{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Folder{}, err
	}
	defer tx.Rollback()
	folders, err := screenFolders(tx, screen)
	if err != nil {
		return Folder{}, err
	}
	level := 1
	if parentID != nil {
		depth, ok := folderDepth(folders, *parentID)
		if !ok {
			return Folder{}, ErrFolderNotFound
		}
		level = depth + 1
	}
	if level > FolderMaxDepth {
		return Folder{}, ErrFolderTooDeep
	}
	if _, taken := siblingNamed(folders, parentID, name); taken {
		return Folder{}, ErrFolderNameTaken
	}
	res, err := tx.Exec(`INSERT INTO folders (screen, parent_id, name, created_at) VALUES (?, ?, ?, ?)`,
		screen, parentID, name, ts(now))
	if err != nil {
		return Folder{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Folder{}, err
	}
	if err := tx.Commit(); err != nil {
		return Folder{}, err
	}
	return Folder{ID: id, Screen: screen, ParentID: parentID, Name: name}, nil
}

// folderName trims a name and checks its length in characters.
func folderName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > FolderNameMax {
		return "", ErrFolderName
	}
	return name, nil
}

// screenFolders reads all folders of a screen, ordered by name ignoring case.
func screenFolders(tx *sql.Tx, screen string) ([]Folder, error) {
	rows, err := tx.Query(`SELECT id, parent_id, name, position FROM folders WHERE screen = ?`, screen)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	folders := []Folder{}
	for rows.Next() {
		f := Folder{Screen: screen}
		if err := rows.Scan(&f.ID, &f.ParentID, &f.Name, &f.Position); err != nil {
			return nil, err
		}
		folders = append(folders, f)
	}
	slices.SortFunc(folders, func(a, b Folder) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	return folders, rows.Err()
}

// folderDepth is the level of folder id, 1 at the top, found by walking the
// parents up; ok is false when folders has no such id.
func folderDepth(folders []Folder, id int64) (depth int, ok bool) {
	parents := make(map[int64]*int64, len(folders))
	for _, f := range folders {
		parents[f.ID] = f.ParentID
	}
	for next := &id; next != nil; depth++ {
		parent, found := parents[*next]
		if !found {
			return 0, false
		}
		next = parent
	}
	return depth, true
}

// siblingNamed finds the folder under parentID whose name equals name
// ignoring case. The UNIQUE constraint misses this at the top level and for
// names that differ in case.
func siblingNamed(folders []Folder, parentID *int64, name string) (Folder, bool) {
	for _, f := range folders {
		same := f.ParentID == nil && parentID == nil ||
			f.ParentID != nil && parentID != nil && *f.ParentID == *parentID
		if same && strings.EqualFold(f.Name, name) {
			return f, true
		}
	}
	return Folder{}, false
}
