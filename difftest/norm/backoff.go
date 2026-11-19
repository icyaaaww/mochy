package norm

import (
	"encoding/json"
	"time"
)

// backoffInRange is what a retry's delay_ms becomes when it is a wait the
// old system could have chosen. Both systems wait 500ms doubling up to 32s
// before retry attempt a (from 1), plus up to a quarter of random jitter,
// so the exact delay is no behaviour and differs on every run; the curve
// is, and a delay off it (a Retry-After honoured, a changed base) stays
// as the number it is and compares.
const backoffInRange = "<backoff>"

// retryDelay is the delay_ms an event's "request_failed" retry replaces
// with backoffInRange when it is within the curve of its attempt.
func retryDelay(m map[string]any) (any, bool) {
	if m["reason"] != "request_failed" {
		return nil, false
	}
	attempt, ok := integer(m["attempt"])
	delay, ok2 := integer(m["delay_ms"])
	if !ok || !ok2 || attempt < 1 {
		return nil, false
	}
	base := min(500<<min(attempt-1, 6), int64(32*time.Second/time.Millisecond))
	if delay < base || delay > base+base/4 {
		return nil, false
	}
	return backoffInRange, true
}

func integer(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	return i, err == nil
}
