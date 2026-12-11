package history

import (
	"testing"
	"time"
)

func dnum(v float64) *float64 { return &v }

var ds0 = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

func TestDownsampleMeanMinMax(t *testing.T) {
	s := Series{Hold: 5 * time.Minute, Points: []Point{
		{At: ds0, Num: dnum(10)}, {At: ds0.Add(time.Minute), Num: dnum(30)},
		{At: ds0.Add(10 * time.Minute), Num: dnum(50)},
	}}
	got := Downsample(s, ds0, ds0.Add(20*time.Minute), 2)
	if len(got) != 2 {
		t.Fatalf("len %d", len(got))
	}
	if *got[0].V != 20 || *got[0].Min != 10 || *got[0].Max != 30 || !got[0].At.Equal(ds0) {
		t.Fatalf("bucket 0 %+v", got[0])
	}
	if *got[1].V != 50 || !got[1].At.Equal(ds0.Add(10*time.Minute)) {
		t.Fatalf("bucket 1 %+v", got[1])
	}
}

func TestDownsampleCapsPoints(t *testing.T) {
	var pts []Point
	for at := ds0; at.Before(ds0.Add(24 * time.Hour)); at = at.Add(time.Minute) {
		pts = append(pts, Point{At: at, Num: dnum(1)})
	}
	got := Downsample(Series{Hold: 5 * time.Minute, Points: pts}, ds0, ds0.Add(24*time.Hour), 96)
	if len(got) != 96 {
		t.Fatalf("%d buckets, want 96", len(got))
	}
	for _, b := range got {
		if b.V == nil || *b.V != 1 {
			t.Fatalf("bucket %+v", b)
		}
	}
}

// A sampled source (Hold > 0) carries its last value for Hold, then draws a
// gap; the clock is advanced through the hold, not switched off.
func TestDownsampleGapAfterHold(t *testing.T) {
	s := Series{Hold: 5 * time.Minute, Points: []Point{{At: ds0.Add(-time.Minute), Num: dnum(42)}}}
	got := Downsample(s, ds0, ds0.Add(10*time.Minute), 10)
	for b := 0; b < 4; b++ {
		if got[b].V == nil || *got[b].V != 42 {
			t.Fatalf("minute %d inside the hold: %+v", b, got[b])
		}
	}
	for b := 4; b < 10; b++ {
		if got[b].V != nil {
			t.Fatalf("minute %d past the hold should be a gap: %v", b, *got[b].V)
		}
	}
}

// A change-only source (Hold zero, Home Assistant) holds its value until the
// next change, however long that is.
func TestDownsampleChangeOnlyHolds(t *testing.T) {
	s := Series{Points: []Point{{At: ds0.Add(-3 * time.Hour), Num: dnum(7)}, {At: ds0.Add(30 * time.Minute), Num: dnum(9)}}}
	got := Downsample(s, ds0, ds0.Add(time.Hour), 4)
	want := []float64{7, 7, 9, 9}
	for i, w := range want {
		if got[i].V == nil || *got[i].V != w {
			t.Fatalf("bucket %d = %v, want %v", i, got[i].V, w)
		}
	}
}

func TestDownsampleNoValueAndEdges(t *testing.T) {
	s := Series{Hold: time.Hour, Points: []Point{{At: ds0, Num: nil}, {At: ds0.Add(time.Hour), Num: dnum(3)}}}
	got := Downsample(s, ds0, ds0.Add(time.Hour), 2)
	if got[0].V != nil {
		t.Fatalf("a bucket whose only point has no value must be empty: %v", *got[0].V)
	}
	if got[1].V == nil || *got[1].V != 3 {
		t.Fatalf("a point at exactly to belongs to the last bucket: %+v", got[1])
	}
	if Downsample(s, ds0, ds0, 10) != nil || Downsample(s, ds0, ds0.Add(time.Hour), 0) != nil {
		t.Fatal("an empty span or no buckets gives nothing")
	}
	if got := Downsample(Series{}, ds0, ds0.Add(time.Hour), 3); len(got) != 3 || got[0].V != nil {
		t.Fatalf("empty series %+v", got)
	}
}
