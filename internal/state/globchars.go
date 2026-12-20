package state

import "strings"

// HasGlobChars reports whether a node id holds a glob metacharacter (*, ?
// or [). Such an id is refused at ingest and skipped for agent maintenance
// windows, since it could stand for more than one node in a scope.
func HasGlobChars(id string) bool { return strings.ContainsAny(id, "*?[") }
