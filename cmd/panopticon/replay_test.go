package main

import (
	"testing"
	"time"
)

func TestRecordEnd(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	if end, over, err := recordEnd("", now); err != nil || over || !end.IsZero() {
		t.Errorf("no -until: %v %v %v", end, over, err)
	}
	end, over, err := recordEnd("2026-12-14T17:30:00Z", now)
	if err != nil || over || !end.Equal(time.Date(2026, 12, 14, 17, 30, 0, 0, time.UTC)) {
		t.Errorf("before the end: %v %v %v", end, over, err)
	}
	if _, over, _ := recordEnd("2026-12-14T17:30:00Z", now.Add(5*24*time.Hour)); !over {
		t.Error("after the end: want over, so a restarted recorder records nothing")
	}
	if _, over, _ := recordEnd("2026-12-14T17:30:00Z", time.Date(2026, 12, 14, 17, 30, 0, 0, time.UTC)); !over {
		t.Error("at the end: want over")
	}
	if _, _, err := recordEnd("14.12.2026", now); err == nil {
		t.Error("bad time: want an error")
	}
}
