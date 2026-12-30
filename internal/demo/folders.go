package demo

import (
	"strconv"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/store"
)

// FolderSeeder is what SeedFolders needs of the store.
type FolderSeeder interface {
	ListRules() ([]engine.Rule, error)
	Folders(screen string) ([]store.Folder, map[string]int64, error)
	CreateFolder(screen string, parentID *int64, name string, now time.Time) (store.Folder, error)
	PlaceItems(screen string, refs []string, folderID *int64) error
}

type demoFolder struct {
	name  string
	items []string // check refs, or rule names on the rules screen
	sub   []demoFolder
}

// The sample folders. orion/telnet and the Check down rule stay unfiled.
var (
	demoCheckFolders = []demoFolder{
		{name: "Infrastructure", sub: []demoFolder{
			{name: "Remote access", items: []string{"heron/tcp22", "finch/tcp22"}},
			{name: "Databases", items: []string{"pike/db"}},
		}},
		{name: "Public sites", sub: []demoFolder{
			{name: "Photos", items: []string{"orion/web", "orion/cert-web", "gw/dns-photos"}},
		}},
		{name: "Lab"},
	}
	demoRuleFolders = []demoFolder{
		{name: "Storage", items: []string{"Disk usage", "RAID failed devices"}},
		{name: "Machines", items: []string{"Memory usage", "Failed systemd units", "Machine unreachable"}},
	}
)

// SeedFolders gives -demo folders once: a screen that has any folder is left as
// it is.
func SeedFolders(db FolderSeeder, now time.Time) error {
	rules, err := db.ListRules()
	if err != nil {
		return err
	}
	ruleRefs := map[string]string{}
	for _, r := range rules {
		ruleRefs[r.Name] = strconv.FormatInt(r.ID, 10)
	}
	if err := seedScreenFolders(db, "checks", demoCheckFolders, func(ref string) string { return ref }, now); err != nil {
		return err
	}
	// A rule the owner deleted or renamed has no ref and is skipped.
	return seedScreenFolders(db, "rules", demoRuleFolders, func(name string) string { return ruleRefs[name] }, now)
}

// seedScreenFolders creates tree on a screen without folders. ref turns an
// item of the tree into its stored ref, "" for one to leave out.
func seedScreenFolders(db FolderSeeder, screen string, tree []demoFolder, ref func(string) string, now time.Time) error {
	have, _, err := db.Folders(screen)
	if err != nil || len(have) > 0 {
		return err
	}
	var create func(parent *int64, folders []demoFolder) error
	create = func(parent *int64, folders []demoFolder) error {
		for _, d := range folders {
			f, err := db.CreateFolder(screen, parent, d.name, now)
			if err != nil {
				return err
			}
			var refs []string
			for _, item := range d.items {
				if r := ref(item); r != "" {
					refs = append(refs, r)
				}
			}
			if len(refs) > 0 {
				if err := db.PlaceItems(screen, refs, &f.ID); err != nil {
					return err
				}
			}
			if err := create(&f.ID, d.sub); err != nil {
				return err
			}
		}
		return nil
	}
	return create(nil, tree)
}
