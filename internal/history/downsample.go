package history

import "time"

// Bucket is one point of a downsampled series: the mean, low and high of the
// values in [At, At+step). V nil means no value in the bucket: the item was
// silent past its hold, or had no numeric value.
type Bucket struct {
	At  time.Time
	V   *float64
	Min *float64
	Max *float64
}

// Downsample cuts the span from to to into n equal buckets and reduces the
// series to one Bucket each, so a chart gets at most n points whatever the
// source's rate. A bucket without points carries the last value before it
// while that value still holds: always for a source that records changes
// only (Hold zero), for Hold after the point otherwise, so a silent item
// draws a gap. A point at exactly to falls in the last bucket.
func Downsample(s Series, from, to time.Time, n int) []Bucket {
	if n < 1 || !to.After(from) {
		return nil
	}
	step := to.Sub(from) / time.Duration(n)
	if step <= 0 {
		step = time.Nanosecond
	}
	out := make([]Bucket, n)
	pts := s.Points
	i := 0
	var last *Point
	for ; i < len(pts) && pts[i].At.Before(from); i++ {
		last = &pts[i]
	}
	for b := 0; b < n; b++ {
		start := from.Add(time.Duration(b) * step)
		end := start.Add(step)
		out[b].At = start
		var sum, lo, hi float64
		count, seen := 0, 0
		for ; i < len(pts) && (pts[i].At.Before(end) || (b == n-1 && !pts[i].At.After(to))); i++ {
			seen++
			p := pts[i]
			last = &pts[i]
			if p.Num == nil {
				continue
			}
			v := *p.Num
			if count == 0 || v < lo {
				lo = v
			}
			if count == 0 || v > hi {
				hi = v
			}
			sum += v
			count++
		}
		switch {
		case count > 0:
			m := sum / float64(count)
			out[b].V, out[b].Min, out[b].Max = &m, &lo, &hi
		case seen == 0 && last != nil && last.Num != nil && (s.Hold == 0 || start.Before(last.At.Add(s.Hold))):
			v := *last.Num
			out[b].V, out[b].Min, out[b].Max = &v, &v, &v
		}
	}
	return out
}
