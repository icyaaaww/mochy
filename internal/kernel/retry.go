package kernel

import "time"

// A reader that a Hint or a Resync wakes has no other trigger: when its
// read fails, nothing tells it to read again. It tries again itself, after
// ReadRetryDelay, until a read succeeds.
const (
	readRetryBase = 250 * time.Millisecond
	// ReadRetryCap bounds the wait, so a database that comes back is
	// noticed within it.
	ReadRetryCap = 8 * time.Second
)

// ReadRetryDelay is the wait before the next try after the failures-th
// consecutive failed read (counted from 1): it starts at 250ms, doubles
// with each failure and stops at ReadRetryCap.
func ReadRetryDelay(failures int) time.Duration {
	d := readRetryBase
	for i := 1; i < failures && d < ReadRetryCap; i++ {
		d *= 2
	}
	return min(d, ReadRetryCap)
}
