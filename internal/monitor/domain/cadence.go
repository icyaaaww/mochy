package domain

import "time"

// NextBeat is the first anchor + k·interval (k ≥ 1) strictly after now,
// or expires when that is earlier. Beats missed while nothing ran collapse
// into this one: a late monitor checks once, not once per missed beat.
func NextBeat(anchor time.Time, interval time.Duration, now, expires time.Time) time.Time {
	k := int64(1)
	if now.After(anchor) {
		k = int64(now.Sub(anchor)/interval) + 1
	}
	next := anchor.Add(time.Duration(k) * interval)
	if expires.Before(next) {
		return expires
	}
	return next
}
