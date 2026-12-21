package channels

import (
	"testing"
	"time"
)

func TestFloodHour(t *testing.T) {
	cet, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip("no time zone data:", err)
	}
	half := time.FixedZone("UTC+05:30", 5*3600+1800)
	utc := func(h, m int) time.Time { return time.Date(2026, 10, 25, h, m, 0, 0, time.UTC) }
	for _, c := range []struct {
		name       string
		now        time.Time
		loc        *time.Location
		start, end time.Time
	}{
		// The fall-back night in a central European zone: 02:00 to 03:00 local happens twice, first
		// in summer time (00:00 to 01:00 UTC), then in winter time (01:00 to
		// 02:00 UTC). Each is its own clock hour.
		{"first 02:30", utc(0, 30), cet, utc(0, 0), utc(1, 0)},
		{"second 02:30", utc(1, 30), cet, utc(1, 0), utc(2, 0)},
		{"03:00 after the change", utc(2, 0), cet, utc(2, 0), utc(3, 0)},
		{"just before the change", utc(0, 59), cet, utc(0, 0), utc(1, 0)},
		// A half-hour zone: 15:40 local is in the hour 15:00 to 16:00 local,
		// 09:30 to 10:30 UTC.
		{"+05:30", utc(10, 10), half, utc(9, 30), utc(10, 30)},
		{"+05:30 at the hour", utc(10, 30), half, utc(10, 30), utc(11, 30)},
	} {
		start, end := floodHour(c.now, c.loc)
		if !start.Equal(c.start) || !end.Equal(c.end) {
			t.Errorf("%s: hour %s to %s, want %s to %s", c.name, start.UTC().Format("15:04"), end.UTC().Format("15:04"),
				c.start.Format("15:04"), c.end.Format("15:04"))
		}
	}
}
