package engine_test

import (
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
)

func TestDigestSetting(t *testing.T) {
	for in, want := range map[string]string{"": "", "daily 8:05": "daily 08:05", " daily 23:59 ": "daily 23:59"} {
		if got, err := engine.NormalizeDigest(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"daily", "weekly 08:00", "daily 25:00", "daily 8"} {
		if _, err := engine.NormalizeDigest(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	e := newEnv(t)
	if _, err := e.eng.CreateRule(engine.Rule{Name: "x", Selector: engine.Selector{Key: "k"}, Raise: "[VALUE] > 1", Clear: "[VALUE] < 1",
		Digest: "hourly"}); err == nil {
		t.Fatal("bad digest accepted by CreateRule")
	}
	r, err := e.eng.CreateRule(engine.Rule{Name: "x", Selector: engine.Selector{Key: "k"}, Raise: "[VALUE] > 1", Clear: "[VALUE] < 1",
		Digest: "daily 7:30"})
	if err != nil || r.Digest != "daily 07:30" {
		t.Fatalf("%+v %v", r, err)
	}
	e.restart()
	rs, _ := e.eng.Rules()
	if rs[len(rs)-1].Digest != "daily 07:30" {
		t.Fatalf("digest not stored: %+v", rs[len(rs)-1])
	}
}

func TestNextDigest(t *testing.T) {
	z, _ := time.LoadLocation("Europe/Zurich")
	cases := []struct{ at, want time.Time }{
		{time.Date(2026, 12, 7, 6, 0, 0, 0, time.UTC), time.Date(2026, 12, 7, 7, 0, 0, 0, time.UTC)},
		{time.Date(2026, 12, 7, 7, 0, 0, 0, time.UTC), time.Date(2026, 12, 8, 7, 0, 0, 0, time.UTC)}, // exactly at: next day
		{time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC), time.Date(2026, 12, 8, 7, 0, 0, 0, time.UTC)},
		{time.Date(2027, 3, 27, 10, 0, 0, 0, time.UTC), time.Date(2027, 3, 28, 6, 0, 0, 0, time.UTC)}, // summer time starts
	}
	for _, c := range cases {
		if got := engine.NextDigest(c.at, 8, 0, z); !got.Equal(c.want) {
			t.Errorf("%s: %s, want %s", c.at, got.UTC(), c.want)
		}
	}
}
