package tracker

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/giovi321/panopticon/internal/state"
)

// refreshNames re-reads the file names of the vault's ops-notes
// directory (the parent of the issues directory).
func (v *Vault) refreshNames() {
	ents, err := os.ReadDir(filepath.Dir(v.Dir))
	names := map[string]string{}
	if err == nil {
		for _, e := range ents {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			base := strings.TrimSuffix(e.Name(), ".md")
			names[strings.ToLower(base)] = base
		}
	}
	v.nmu.Lock()
	v.docNames = names
	v.nmu.Unlock()
}

func (v *Vault) fileNames() map[string]string {
	v.nmu.Lock()
	n := v.docNames
	v.nmu.Unlock()
	if n == nil {
		v.refreshNames()
		v.nmu.Lock()
		n = v.docNames
		v.nmu.Unlock()
	}
	return n
}

// DisplayName is the name a node carries in vault notes: (1) the base name
// of the node's doc path without ".md"; else (2) the name of a note in the
// ops-notes directory equal to the node id, ignoring case; else
// (3) the node's name (the id when the name is empty).
func DisplayName(n state.Node, docNames map[string]string) string {
	if n.Doc != "" {
		if b := strings.TrimSuffix(path.Base(n.Doc), ".md"); b != "" && b != "." && b != "/" {
			return b
		}
	}
	if f, ok := docNames[strings.ToLower(n.ID)]; ok {
		return f
	}
	if n.Name != "" {
		return n.Name
	}
	return n.ID
}

// Display is the vault name for a node given by id or by name. A reference
// that matches no known node is looked up as an id among the notes, and
// otherwise returned unchanged.
func (v *Vault) Display(ref string) string {
	names := v.fileNames()
	if v.Nodes != nil {
		var byName *state.Node
		ns := v.Nodes()
		for i := range ns {
			if ns[i].ID == ref {
				return DisplayName(ns[i], names)
			}
			if byName == nil && strings.EqualFold(ns[i].ID, ref) || byName == nil && ns[i].Name != "" && ns[i].Name == ref {
				byName = &ns[i]
			}
		}
		if byName != nil {
			return DisplayName(*byName, names)
		}
	}
	if f, ok := names[strings.ToLower(ref)]; ok {
		return f
	}
	return ref
}

// displayText replaces node ids and names in thread text by their vault
// names.
func (v *Vault) displayText(s string) string {
	if v.Nodes == nil {
		return s
	}
	names := v.fileNames()
	type pair struct{ from, to string }
	var ps []pair
	for _, n := range v.Nodes() {
		d := DisplayName(n, names)
		for _, f := range []string{n.ID, n.Name} {
			if f != "" && f != d {
				ps = append(ps, pair{f, d})
			}
		}
	}
	sort.Slice(ps, func(i, j int) bool { return len(ps[i].from) > len(ps[j].from) })
	for _, p := range ps {
		re := regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_-])` + regexp.QuoteMeta(p.from) + `($|[^A-Za-z0-9_-])`)
		for {
			out := re.ReplaceAllString(s, "${1}"+strings.ReplaceAll(p.to, "$", "$$")+"${2}")
			if out == s {
				break
			}
			s = out
		}
	}
	return s
}
