package main

import "runtime/debug"

// Set at build time with -ldflags "-X main.version=... -X main.commit=...
// -X main.buildDate=...". The Dockerfile, the Makefile and CI pass them.
var (
	version   = "dev"
	commit    = ""
	buildDate = ""
)

// buildInfo returns the version, commit and build date of this binary.
// Values not set by -ldflags fall back to the VCS stamp that go build
// records (vcs.revision, vcs.time), then to "unknown".
func buildInfo() (v, c, d string) {
	settings := map[string]string{}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			settings[s.Key] = s.Value
		}
	}
	return resolveBuild(version, commit, buildDate, settings)
}

func resolveBuild(v, c, d string, vcs map[string]string) (string, string, string) {
	if v == "" {
		v = "dev"
	}
	if c == "" {
		c = vcs["vcs.revision"]
	}
	if c == "" {
		c = "unknown"
	}
	if d == "" {
		d = vcs["vcs.time"]
	}
	if d == "" {
		d = "unknown"
	}
	return v, c, d
}
