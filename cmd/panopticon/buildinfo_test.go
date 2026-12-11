package main

import "testing"

func TestResolveBuild(t *testing.T) {
	sha := "0123456789abcdef0123456789abcdef01234567"
	cases := []struct {
		name       string
		v, c, d    string
		vcs        map[string]string
		wv, wc, wd string
	}{
		{"ldflags win", "sha-0123456", sha, "2026-12-08T10:00:00Z", map[string]string{"vcs.revision": "ffff", "vcs.time": "2020-01-01T00:00:00Z"}, "sha-0123456", sha, "2026-12-08T10:00:00Z"},
		{"vcs fallback", "dev", "", "", map[string]string{"vcs.revision": sha, "vcs.time": "2026-12-01T09:00:00Z"}, "dev", sha, "2026-12-01T09:00:00Z"},
		{"nothing known", "", "", "", map[string]string{}, "dev", "unknown", "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, c, d := resolveBuild(tc.v, tc.c, tc.d, tc.vcs)
			if v != tc.wv || c != tc.wc || d != tc.wd {
				t.Fatalf("got %q %q %q, want %q %q %q", v, c, d, tc.wv, tc.wc, tc.wd)
			}
		})
	}
}
