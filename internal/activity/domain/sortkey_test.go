package domain

import (
	"testing"
	"time"
)

func TestTimeKey(t *testing.T) {
	base := time.Date(2026, 10, 11, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{time.Date(2026, 10, 11, 8, 0, 0, 123456789, time.FixedZone("UTC+8", 8*3600)), "2026-10-11T00:00:00123456789"},
		{base.Add(123456788), "2026-10-11T00:00:00123456788"},
		{base, "2026-10-11T00:00:00000000000"},
		{base.Add(100 * time.Millisecond), "2026-10-11T00:00:00100000000"},
		{time.Time{}, "0001-01-01T00:00:00000000000"},
	} {
		got := TimeKey(c.at)
		if got != c.want || len(got) != 28 {
			t.Errorf("TimeKey(%v) = %q, want %q (28 bytes)", c.at, got, c.want)
		}
	}
	// Byte order is time order, at a nanosecond apart and across fractions
	// that print with different lengths.
	for _, pair := range [][2]time.Time{
		{base.Add(time.Nanosecond), base},
		{base.Add(time.Second + time.Nanosecond), base.Add(time.Second)},
		{base.Add(150 * time.Millisecond), base.Add(100 * time.Millisecond)},
		{base.Add(100 * time.Millisecond), base.Add(90 * time.Millisecond)},
		{base.Add(time.Second), base.Add(999999999)},
	} {
		if !(TimeKey(pair[0]) > TimeKey(pair[1])) {
			t.Errorf("TimeKey(%v) = %q does not sort above TimeKey(%v) = %q", pair[0], TimeKey(pair[0]), pair[1], TimeKey(pair[1]))
		}
	}
}
