package store

import (
	"cmp"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits of the folders on the Checks and Rules screens.
const (
	FolderMaxDepth = 6
	FolderNameMax  = 80
	FolderRefsMax  = 500
	folderRefMax   = 200 // characters of one item ref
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

// FolderChange is a PATCH: nil fields stay. With Move, ParentID is the new
// parent and nil moves the folder to top level.
type FolderChange struct {
	Name     *string
	Move     bool
	ParentID *int64
	Position *int
}

// UpdateFolder renames, moves and positions a folder, all of the change or none.
func (s *Store) UpdateFolder(id int64, c FolderChange) (Folder, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Folder{}, err
	}
	defer tx.Rollback()
	var screen string
	err = tx.QueryRow(`SELECT screen FROM folders WHERE id = ?`, id).Scan(&screen)
	if errors.Is(err, sql.ErrNoRows) {
		return Folder{}, ErrFolderNotFound
	}
	if err != nil {
		return Folder{}, err
	}
	folders, err := screenFolders(tx, screen)
	if err != nil {
		return Folder{}, err
	}
	i := slices.IndexFunc(folders, func(f Folder) bool { return f.ID == id })
	f := folders[i]
	if c.Name != nil {
		if f.Name, err = folderName(*c.Name); err != nil {
			return Folder{}, err
		}
	}
	if c.Move {
		if c.ParentID != nil {
			level, ok := folderDepth(folders, *c.ParentID)
			if !ok {
				return Folder{}, ErrFolderNotFound
			}
			if folderWithin(folders, *c.ParentID, id) {
				return Folder{}, ErrFolderIntoItself
			}
			if level+folderHeight(folders, id) > FolderMaxDepth {
				return Folder{}, ErrFolderTooDeep
			}
		}
		f.ParentID = c.ParentID
	}
	// The name has to be free where the folder ends up, itself aside.
	if c.Name != nil || c.Move {
		others := slices.Delete(slices.Clone(folders), i, i+1)
		if _, taken := siblingNamed(others, f.ParentID, f.Name); taken {
			return Folder{}, ErrFolderNameTaken
		}
	}
	if c.Position != nil {
		f.Position = *c.Position
	}
	if _, err := tx.Exec(`UPDATE folders SET name = ?, parent_id = ?, position = ? WHERE id = ?`,
		f.Name, f.ParentID, f.Position, id); err != nil {
		return Folder{}, err
	}
	if err := tx.Commit(); err != nil {
		return Folder{}, err
	}
	return f, nil
}

// DeleteFolder removes a folder. Its subfolders and items move to its parent,
// and at the top level its items become unfiled. A subfolder whose name the
// parent already holds merges into that folder, all the way down.
func (s *Store) DeleteFolder(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var screen string
	err = tx.QueryRow(`SELECT screen FROM folders WHERE id = ?`, id).Scan(&screen)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrFolderNotFound
	}
	if err != nil {
		return err
	}
	folders, err := screenFolders(tx, screen)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(folders, func(f Folder) bool { return f.ID == id })
	target := folders[i].ParentID
	// A subfolder may carry the deleted folder's own name. Its row stays until
	// the end, so it gets a name no folder can have (names are trimmed).
	if _, err := tx.Exec(`UPDATE folders SET name = ' ' || id WHERE id = ?`, id); err != nil {
		return err
	}
	others := slices.Delete(slices.Clone(folders), i, i+1)
	for _, c := range others {
		if c.ParentID == nil || *c.ParentID != id {
			continue
		}
		if err := placeFolder(tx, others, c, target); err != nil {
			return err
		}
	}
	if target == nil {
		_, err = tx.Exec(`DELETE FROM folder_items WHERE folder_id = ?`, id)
	} else {
		_, err = tx.Exec(`UPDATE folder_items SET folder_id = ? WHERE folder_id = ?`, *target, id)
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM folders WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// placeFolder puts c under parentID. When a folder there has its name, c
// merges into that one instead: items and subfolders move, then c goes.
func placeFolder(tx *sql.Tx, folders []Folder, c Folder, parentID *int64) error {
	dst, clash := siblingNamed(folders, parentID, c.Name)
	if !clash {
		_, err := tx.Exec(`UPDATE folders SET parent_id = ? WHERE id = ?`, parentID, c.ID)
		return err
	}
	if _, err := tx.Exec(`UPDATE folder_items SET folder_id = ? WHERE folder_id = ?`, dst.ID, c.ID); err != nil {
		return err
	}
	for _, sub := range folders {
		if sub.ParentID == nil || *sub.ParentID != c.ID {
			continue
		}
		if err := placeFolder(tx, folders, sub, &dst.ID); err != nil {
			return err
		}
	}
	// The cascade would take anything still inside, so this comes last.
	_, err := tx.Exec(`DELETE FROM folders WHERE id = ?`, c.ID)
	return err
}

// PlaceItems puts the items of a screen into a folder, one folder per item; a
// nil folderID unfiles them. All refs are placed or none. The store does not
// check that an item exists.
func (s *Store) PlaceItems(screen string, refs []string, folderID *int64) error {
	if !ValidScreen(screen) {
		return ErrFolderScreen
	}
	if len(refs) < 1 || len(refs) > FolderRefsMax {
		return ErrFolderRef
	}
	for _, ref := range refs {
		if !validRef(screen, ref) {
			return ErrFolderRef
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if folderID != nil {
		folders, err := screenFolders(tx, screen)
		if err != nil {
			return err
		}
		if _, ok := folderDepth(folders, *folderID); !ok {
			return ErrFolderNotFound
		}
	}
	for _, ref := range refs {
		if folderID == nil {
			_, err = tx.Exec(`DELETE FROM folder_items WHERE screen = ? AND item_ref = ?`, screen, ref)
		} else {
			_, err = tx.Exec(`INSERT INTO folder_items (screen, item_ref, folder_id) VALUES (?, ?, ?)
				ON CONFLICT (screen, item_ref) DO UPDATE SET folder_id = excluded.folder_id`, screen, ref, *folderID)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// validRef reports whether ref can name an item of screen: a check is node/id,
// a rule its id written the way DeleteRule looks it up.
func validRef(screen, ref string) bool {
	if n := utf8.RuneCountInString(ref); n < 1 || n > folderRefMax {
		return false
	}
	if screen == "checks" {
		return strings.Contains(ref, "/")
	}
	id, err := strconv.ParseInt(ref, 10, 64)
	return err == nil && id > 0 && strconv.FormatInt(id, 10) == ref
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

// folderWithin reports whether folder id is top or lies inside it.
func folderWithin(folders []Folder, id, top int64) bool {
	parents := make(map[int64]*int64, len(folders))
	for _, f := range folders {
		parents[f.ID] = f.ParentID
	}
	for next := &id; next != nil; next = parents[*next] {
		if *next == top {
			return true
		}
	}
	return false
}

// folderHeight is the number of levels of the subtree at id, 1 without children.
func folderHeight(folders []Folder, id int64) int {
	height := 1
	for _, f := range folders {
		if f.ParentID != nil && *f.ParentID == id {
			height = max(height, 1+folderHeight(folders, f.ID))
		}
	}
	return height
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
