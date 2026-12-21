package config

import (
	"strings"
	"testing"
)

func TestGateFloodConfig(t *testing.T) {
	c, err := loadTriage(t, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if f := c.Gate.Flood; f.MaxPerHour == nil || *f.MaxPerHour != 10 {
		t.Errorf("defaults %+v, want 10 pages per hour", f)
	}
	if d := Default().Gate.Flood; d.MaxPerHour == nil || *d.MaxPerHour != 10 {
		t.Errorf("Default() %+v", d)
	}
	c, err = loadTriage(t, "gate:\n  flood:\n    max_per_hour: 0\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if f := c.Gate.Flood; *f.MaxPerHour != 0 {
		t.Errorf("explicit 0 lost: %+v", f)
	}
	for _, body := range []string{
		"gate:\n  flood:\n    max_per_hour: -1\n",
		"gate:\n  flood:\n    max_per_hour: 1001\n",
	} {
		if _, err := loadTriage(t, body, nil); err == nil || !strings.Contains(err.Error(), "gate.flood.max_per_hour") {
			t.Errorf("%q: error %v", body, err)
		}
	}
}
