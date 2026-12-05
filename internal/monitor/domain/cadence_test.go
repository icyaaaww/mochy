package domain_test

import (
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/monitor/domain"
)

func TestNextBeat(t *testing.T) {
	iv := 10 * time.Minute
	far := t0.Add(24 * time.Hour)
	for name, c := range map[string]struct {
		now, expires, want time.Time
	}{
		"at the anchor: one interval on":         {now: t0, expires: far, want: t0.Add(iv)},
		"before the anchor: the first beat":      {now: t0.Add(-time.Hour), expires: far, want: t0.Add(iv)},
		"between beats: the next one":            {now: t0.Add(13 * time.Minute), expires: far, want: t0.Add(20 * time.Minute)},
		"on a beat: strictly after it":           {now: t0.Add(20 * time.Minute), expires: far, want: t0.Add(30 * time.Minute)},
		"many beats missed: one catch-up":        {now: t0.Add(5*time.Hour + time.Second), expires: far, want: t0.Add(5*time.Hour + iv)},
		"beats stay on the anchor's grid":        {now: t0.Add(31*time.Minute + 7*time.Second), expires: far, want: t0.Add(40 * time.Minute)},
		"capped at the expiry":                   {now: t0.Add(55 * time.Minute), expires: t0.Add(57 * time.Minute), want: t0.Add(57 * time.Minute)},
		"a beat exactly at the expiry stays":     {now: t0.Add(55 * time.Minute), expires: t0.Add(time.Hour), want: t0.Add(time.Hour)},
		"an expiry already passed is the answer": {now: t0.Add(2 * time.Hour), expires: t0.Add(time.Hour), want: t0.Add(time.Hour)},
	} {
		t.Run(name, func(t *testing.T) {
			if got := domain.NextBeat(t0, iv, c.now, c.expires); !got.Equal(c.want) {
				t.Fatalf("next beat %v, want %v", got, c.want)
			}
		})
	}
}
