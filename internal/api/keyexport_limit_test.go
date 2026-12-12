package api

import (
	"testing"
	"time"
)

func TestExportLimiterWindow(t *testing.T) {
	var l exportLimiter
	t0 := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	for i := 0; i < exportsPerHour; i++ {
		if wait, ok := l.allow(t0.Add(time.Duration(i) * time.Minute)); !ok {
			t.Fatalf("export %d refused, wait %v", i, wait)
		}
	}
	wait, ok := l.allow(t0.Add(10 * time.Minute))
	if ok || wait != 50*time.Minute {
		t.Errorf("over the limit: ok %v wait %v", ok, wait)
	}
	if _, ok := l.allow(t0.Add(time.Hour)); !ok {
		t.Error("the first export left the window and the next one was refused")
	}
}
