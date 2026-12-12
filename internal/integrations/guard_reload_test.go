package integrations

import (
	"errors"
	"net/netip"
	"sync"
	"testing"
)

// SetAllow replaces the allowlist while checks run; the next check sees it.
func TestGuardAllowReload(t *testing.T) {
	g := &Guard{Allow: mustPrefixes(t, "10.0.0.0/8")}
	a := netip.MustParseAddr("198.51.100.7")
	if err := g.Check(a, nil); !errors.Is(err, ErrRefused) {
		t.Fatalf("before: %v", err)
	}
	g.SetAllow(mustPrefixes(t, "198.51.100.0/24"))
	if err := g.Check(a, nil); err != nil {
		t.Fatalf("after: %v", err)
	}
	if err := g.Check(netip.MustParseAddr("10.1.2.3"), nil); !errors.Is(err, ErrRefused) {
		t.Fatalf("old range still allowed: %v", err)
	}
	// The refusal names the one setting.
	err := g.Check(netip.MustParseAddr("203.0.113.9"), nil)
	if err == nil || !contains(err.Error(), "network.allow") {
		t.Errorf("message %v", err)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// Checks and replacements run together without a race or a torn list.
func TestGuardAllowReloadConcurrent(t *testing.T) {
	g := &Guard{Allow: mustPrefixes(t, "10.0.0.0/8")}
	a := netip.MustParseAddr("10.0.0.1")
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 2000; j++ {
				if err := g.Check(a, nil); err != nil {
					t.Errorf("check: %v", err)
					return
				}
			}
		}()
	}
	for j := 0; j < 500; j++ {
		g.SetAllow(mustPrefixes(t, "10.0.0.0/8", "198.51.100.0/24"))
		g.SetAllow(mustPrefixes(t, "10.0.0.0/8"))
	}
	wg.Wait()
}
