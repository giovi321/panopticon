package integrations

import (
	"strings"
	"testing"
	"time"
)

func TestFormatDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{30 * time.Second: "30s", time.Minute: "1m", 90 * time.Second: "1m30s",
		2 * time.Hour: "2h", 7 * 24 * time.Hour: "7d", 0: "0s"} {
		if got := formatDuration(d); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
		if back, err := parseDuration(want); err != nil || back != d {
			t.Errorf("%q parses to %v %v", want, back, err)
		}
	}
}

func TestDefaultsNormalize(t *testing.T) {
	// Every default of the common fields must pass its own check.
	for _, mode := range []string{ModePoll, ModePush} {
		m := Manifest{Mode: mode, Interval: 30 * time.Second}
		s := Schema{Fields: commonFields(m)}
		if _, err := s.Normalize(Config{}); err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
	}
}

func TestNodeFieldIsText(t *testing.T) {
	s := Schema{Fields: []Field{{Key: "n", Type: FieldNode}}}
	out, err := s.Normalize(Config{"n": "orion"})
	if err != nil || out["n"] != "orion" {
		t.Fatalf("text: %v %v", out, err)
	}
	if _, err := s.Normalize(Config{"n": 3}); err == nil || !strings.Contains(err.Error(), "must be text") {
		t.Errorf("number: %v", err)
	}
	if _, err := s.Normalize(Config{"n": strings.Repeat("a", 1025)}); err == nil {
		t.Error("1025 characters accepted")
	}
}
