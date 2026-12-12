package config

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Clone returns a deep copy, so a copy can be changed and resolved without
// touching the original.
func (c Config) Clone() Config {
	raw, err := json.Marshal(c)
	if err != nil {
		panic(fmt.Sprintf("config clone: %v", err))
	}
	var out Config
	if err := json.Unmarshal(raw, &out); err != nil {
		panic(fmt.Sprintf("config clone: %v", err))
	}
	return out
}

// Validate runs the loader's resolve and validate checks on a copy and
// returns the first error, which names the key. It does not need the
// variables that hold secrets: a named variable counts as present. The
// receiver is not changed.
func (c *Config) Validate() error {
	cp := c.Clone()
	return cp.Resolve(func(string) string { return "$2" + strings.Repeat("x", 62) })
}
