// Package docker turns the container lists of server-status-go into
// container and stack nodes, their links and their items, and forgets the
// ones that are gone for good (docs/DECISIONS.md, 2026-12-08: Docker,
// Proxmox and kinds).
package docker

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

const maxID = 64

// slug lowercases s and replaces every character outside [a-z0-9._-] with
// "-". It reports whether anything other than the case changed.
func slug(s string) (string, bool) {
	var b strings.Builder
	lossy := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
			lossy = true
		}
	}
	return b.String(), lossy
}

func hash6(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:6]
}

// withHash cuts base so that "-<hash>" fits in 64 characters and appends it.
func withHash(base, full string) string {
	h := hash6(full)
	if len(base) > maxID-7 {
		base = base[:maxID-7]
	}
	return strings.TrimRight(base, "-._") + "-" + h
}

// ContainerID is the node id of a container: <host>.<name>, lowercased,
// with characters outside [a-z0-9._-] replaced by "-". A name that does not
// fit in 64 characters is cut and gets a 6-hex hash of host and full name.
func ContainerID(host, name string) string {
	base, _ := slug(host + "." + name)
	if len(base) > maxID {
		return withHash(base, host+"/"+name)
	}
	return base
}

// StackID is the node id of a compose project: <host>.stack.<project>,
// with the same rules as ContainerID.
func StackID(host, project string) string {
	base, _ := slug(host + ".stack." + project)
	if len(base) > maxID {
		return withHash(base, host+"/stack/"+project)
	}
	return base
}

// containerIDs maps each container name of one host's list to its node id.
// Names that collide after lowercasing (Docker names are case sensitive)
// keep the plain id for the name that is already lowercase and get the
// hash suffix otherwise, so the plain one keeps its node.
func containerIDs(host string, names []string) map[string]string {
	out := make(map[string]string, len(names))
	byID := map[string][]string{}
	for _, n := range names {
		id := ContainerID(host, n)
		out[n] = id
		byID[id] = append(byID[id], n)
	}
	for id, ns := range byID {
		if len(ns) < 2 {
			continue
		}
		for _, n := range ns {
			if s, lossy := slug(n); s == n && !lossy {
				continue // the name is its own id: keeps the plain one
			}
			out[n] = withHash(id, host+"/"+n)
		}
	}
	return out
}
