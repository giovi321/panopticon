package config

import (
	"strings"
	"testing"
	"time"
)

func TestGateBurstConfig(t *testing.T) {
	c, err := loadTriage(t, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if b := c.Gate.Burst; b.MaxPages == nil || *b.MaxPages != 1 || b.Window.Duration != 15*time.Minute {
		t.Errorf("defaults %+v, want 1 page in 15m", b)
	}
	if d := Default().Gate.Burst; d.MaxPages == nil || *d.MaxPages != 1 || d.Window.Duration != 15*time.Minute {
		t.Errorf("Default() %+v", d)
	}
	c, err = loadTriage(t, "gate:\n  burst:\n    max_pages: 0\n    window: 1h\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if b := c.Gate.Burst; *b.MaxPages != 0 || b.Window.Duration != time.Hour {
		t.Errorf("explicit values lost: %+v", b)
	}
	for _, body := range []string{
		"gate:\n  burst:\n    max_pages: -1\n",
		"gate:\n  burst:\n    max_pages: 51\n",
	} {
		if _, err := loadTriage(t, body, nil); err == nil || !strings.Contains(err.Error(), "gate.burst.max_pages") {
			t.Errorf("%q: error %v", body, err)
		}
	}
	for _, body := range []string{
		"gate:\n  burst:\n    window: 30s\n",
		"gate:\n  burst:\n    window: 25h\n",
	} {
		if _, err := loadTriage(t, body, nil); err == nil || !strings.Contains(err.Error(), "gate.burst.window") {
			t.Errorf("%q: error %v", body, err)
		}
	}
}
