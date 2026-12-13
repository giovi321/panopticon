package history

// Overview is what the history sources endpoint serves next to the order
// the fetcher asks in: the configured list, what of it is not served and
// why, the integration instances that can serve history, and the old
// history settings still set.
type Overview struct {
	// Labels maps source names (instance ids, type names, own) to their
	// names for people.
	Labels map[string]string `json:"labels"`
	// Configured is the effective history.sources.
	Configured []string `json:"configured"`
	// Missing lists the configured names that serve nothing now, with why.
	Missing []Missing `json:"missing"`
	// Candidates are the integration instances whose type serves history,
	// enabled or not.
	Candidates []Candidate `json:"candidates"`
	// LegacyKeys are the old history settings still set, with where.
	LegacyKeys []LegacyKey `json:"legacyKeys"`
	// Notice is set while the old history settings still drive a source.
	Notice string `json:"notice"`
}

// Missing is a configured source that serves nothing now.
type Missing struct {
	ID  string `json:"id"`
	Why string `json:"why"`
}

// Candidate is an integration instance that can serve history.
type Candidate struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	TypeName string `json:"typeName"`
	Enabled  bool   `json:"enabled"`
}

// LegacyKey is an old setting still set: in the file, the environment or
// the database.
type LegacyKey struct {
	Key    string `json:"key"`
	Source string `json:"source"`
}
