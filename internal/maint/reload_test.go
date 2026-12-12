package maint_test

import (
	"sync"
	"testing"
	"time"

	"github.com/giovi321/panopticon/internal/demo"
	"github.com/giovi321/panopticon/internal/maint"
)

// A new switch duration applies to the next "on" with no new Manager.
func TestSetSwitchFor(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	m := maint.New(demo.NewMaintRepo(now), nil, func() time.Time { return now }, nil, time.UTC, 2*time.Hour, nil)
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	ws, _, err := m.Switch(true, "", "alex")
	if err != nil || len(ws) != 1 || !ws[0].Until.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("before: %v %+v", err, ws)
	}
	if _, _, err := m.Switch(false, "", "alex"); err != nil {
		t.Fatal(err)
	}
	m.SetSwitchFor(30 * time.Minute)
	ws, _, err = m.Switch(true, "", "alex")
	if err != nil || len(ws) != 1 || !ws[0].Until.Equal(now.Add(30*time.Minute)) {
		t.Fatalf("after: %v %+v", err, ws)
	}
	// A value below the minimum keeps the one in force.
	m.SetSwitchFor(0)
	if _, _, err := m.Switch(false, "", "alex"); err != nil {
		t.Fatal(err)
	}
	ws, _, _ = m.Switch(true, "", "alex")
	if len(ws) != 1 || !ws[0].Until.Equal(now.Add(30*time.Minute)) {
		t.Errorf("zero replaced the duration: %+v", ws)
	}
}

// Setting the time zone while windows are read does not race.
func TestSetZoneWhileInUse(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	m := maint.New(demo.NewMaintRepo(now), nil, func() time.Time { return now }, nil, time.UTC, 2*time.Hour, nil)
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	zone, _ := time.LoadLocation("Europe/Zurich")
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			m.SetZone(zone)
			m.SetZone(time.UTC)
			m.SetZone(nil)
		}
	}()
	for i := 0; i < 500; i++ {
		_ = m.Tick()
	}
	wg.Wait()
	if m.Zone() != time.UTC {
		t.Errorf("zone %v", m.Zone())
	}
}
