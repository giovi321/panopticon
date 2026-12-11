// Package topo holds the map: the nodes' map fields, the links between
// nodes, their validation and the import of outage-dependencies.json.
//
// A link from A to B means A depends on B (A runs on B). B is the parent for
// failure purposes: when B is down, A's issues fold into B's.
package topo

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid")
	ErrConflict = errors.New("conflict")
)

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// Link types.
const (
	RunsOn     = "runs_on"
	PoweredBy  = "powered_by"
	NetworkVia = "network_via"
	Feeds      = "feeds"
	Watches    = "watches"
	// MemberOf links a container to its compose stack. Failure passes, so a
	// stack that is down folds its containers' issues.
	MemberOf = "member_of"
)

// LinkTypes lists the link types in the order the UI offers them.
var LinkTypes = []string{RunsOn, PoweredBy, NetworkVia, Feeds, Watches, MemberOf}

// Link origins.
const (
	OriginManual = "manual"
	OriginImport = "import"
	// OriginDocker marks a link drawn from a host's container list.
	OriginDocker = "docker"
)

// Node kinds.
var Kinds = []string{"site", "host", "vm", "lxc", "container", "stack", "service", "device", "network"}

type Link struct {
	ID            int64  `json:"id"`
	From          string `json:"from"`
	To            string `json:"to"`
	Type          string `json:"type"`
	FailurePasses bool   `json:"failurePasses"`
	Note          string `json:"note"`
	Origin        string `json:"origin"`
}

// DefaultPasses is the failurePasses value of a link type when none is given.
func DefaultPasses(typ string) bool {
	switch typ {
	case RunsOn, PoweredBy, NetworkVia, MemberOf:
		return true
	}
	return false
}

func oneOf(v string, set []string) bool {
	for _, s := range set {
		if v == s {
			return true
		}
	}
	return false
}

var idRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// ValidID checks a node id: lowercase letters, digits, dot, dash and
// underscore, starting with a letter or digit, at most 64 characters. Ids
// reported by server-status-go (for example orion) have this shape.
func ValidID(id string) error {
	if !idRE.MatchString(id) {
		return invalid("id %q: use lowercase letters, digits, '.', '-' or '_', starting with a letter or digit, at most 64 characters", id)
	}
	return nil
}

// ValidateLink checks a link against the nodes and the other links. links
// may contain l itself (same ID); it is skipped. It returns the link with
// its text fields trimmed.
func ValidateLink(l Link, hasNode func(string) bool, links []Link) (Link, error) {
	l.From, l.To, l.Note = strings.TrimSpace(l.From), strings.TrimSpace(l.To), strings.TrimSpace(l.Note)
	switch {
	case l.From == "":
		return l, invalid("from is required: the id of the node that depends")
	case l.To == "":
		return l, invalid("to is required: the id of the node it depends on")
	case !oneOf(l.Type, LinkTypes):
		return l, invalid("type %q: must be one of %s", l.Type, strings.Join(LinkTypes, ", "))
	case l.From == l.To:
		return l, invalid("to: a link from %s to itself is not allowed", l.From)
	case len(l.Note) > 1000:
		return l, invalid("note: at most 1000 characters")
	}
	if !hasNode(l.From) {
		return l, invalid("from: no node %q", l.From)
	}
	if !hasNode(l.To) {
		return l, invalid("to: no node %q", l.To)
	}
	others := make([]Link, 0, len(links))
	for _, o := range links {
		if o.ID == l.ID && l.ID != 0 {
			continue
		}
		if o.From == l.From && o.To == l.To && o.Type == l.Type {
			return l, fmt.Errorf("%w: a %s link from %s to %s exists already (id %d)", ErrConflict, l.Type, l.From, l.To, o.ID)
		}
		others = append(others, o)
	}
	if l.FailurePasses {
		if path := FailurePath(others, l.To, l.From); path != nil {
			return l, invalid("to: %s -> %s would close a loop of failure-passing links (%s already depends on %s through %s)",
				l.From, l.To, l.To, l.From, strings.Join(path, " -> "))
		}
	}
	return l, nil
}

// FailurePath returns a path of node ids from a to b over failure-passing
// links (a depends on ... depends on b), or nil when there is none.
func FailurePath(links []Link, a, b string) []string {
	up := parents(links)
	prev := map[string]string{a: ""}
	queue := []string{a}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == b {
			var path []string
			for n := b; n != ""; n = prev[n] {
				path = append([]string{n}, path...)
			}
			return path
		}
		for _, p := range up[cur] {
			if _, seen := prev[p]; !seen {
				prev[p] = cur
				queue = append(queue, p)
			}
		}
	}
	return nil
}

// parents maps each node to the nodes it depends on over failure-passing
// links, sorted for a stable walk.
func parents(links []Link) map[string][]string {
	up := map[string][]string{}
	for _, l := range links {
		if l.FailurePasses {
			up[l.From] = append(up[l.From], l.To)
		}
	}
	for k := range up {
		sort.Strings(up[k])
	}
	return up
}

// Ancestor is a node reachable upwards over failure-passing links, with the
// number of links on the shortest way to it.
type Ancestor struct {
	Node string
	Dist int
}

// Ancestors lists every failure-passing ancestor of id, nearest first.
func Ancestors(links []Link, id string) []Ancestor {
	up := parents(links)
	dist := map[string]int{id: 0}
	queue := []string{id}
	var out []Ancestor
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, p := range up[cur] {
			if _, seen := dist[p]; seen {
				continue
			}
			dist[p] = dist[cur] + 1
			out = append(out, Ancestor{Node: p, Dist: dist[p]})
			queue = append(queue, p)
		}
	}
	return out
}

// NodeInput is the body of POST /api/map/nodes.
type NodeInput struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Doc     string   `json:"doc"`
	Tags    []string `json:"tags"`
	Address string   `json:"address"`
	X       *float64 `json:"x"`
	Y       *float64 `json:"y"`
}

func checkKind(k string) error {
	if !oneOf(k, Kinds) {
		return invalid("kind %q: must be one of %s", k, strings.Join(Kinds, ", "))
	}
	return nil
}

func checkName(n string) (string, error) {
	n = strings.TrimSpace(n)
	if len(n) > 128 {
		return n, invalid("name: at most 128 characters")
	}
	return n, nil
}

// checkDoc accepts a vault-relative path to a markdown note, such as
// ops-notes/WREN.md, or an empty string.
func checkDoc(d string) (string, error) {
	d = strings.TrimSpace(d)
	if d == "" {
		return "", nil
	}
	switch {
	case len(d) > 255:
		return d, invalid("doc: at most 255 characters")
	case !strings.HasSuffix(strings.ToLower(d), ".md"):
		return d, invalid("doc %q: must name a markdown note ending in .md, for example ops-notes/WREN.md", d)
	case strings.HasPrefix(d, "/") || strings.Contains(d, "\\") || strings.Contains(d, ":"):
		return d, invalid("doc %q: must be a path relative to the vault, with forward slashes", d)
	}
	for _, part := range strings.Split(d, "/") {
		if part == "" || part == "." || part == ".." {
			return d, invalid("doc %q: empty, '.' or '..' path parts are not allowed", d)
		}
	}
	return d, nil
}

func checkTags(tags []string) ([]string, error) {
	if len(tags) > 32 {
		return nil, invalid("tags: at most 32")
	}
	var out []string
	seen := map[string]bool{}
	for i, t := range tags {
		t = strings.TrimSpace(t)
		switch {
		case t == "":
			return nil, invalid("tags[%d]: empty tag", i)
		case len(t) > 64:
			return nil, invalid("tags[%d]: at most 64 characters", i)
		case seen[t]:
			return nil, invalid("tags[%d]: %q appears twice", i, t)
		}
		seen[t] = true
		out = append(out, t)
	}
	return out, nil
}

func checkAddress(a string) (string, error) {
	a = strings.TrimSpace(a)
	if len(a) > 255 {
		return a, invalid("address: at most 255 characters")
	}
	return a, nil
}

func checkCoord(field string, v *float64) error {
	if v != nil && (math.IsNaN(*v) || math.IsInf(*v, 0) || math.Abs(*v) > 1e7) {
		return invalid("%s: must be a finite number within ±10000000", field)
	}
	return nil
}
