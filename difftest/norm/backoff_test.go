package norm

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func retryEvent(reason string, attempt, delay int) map[string]any {
	return map[string]any{"reason": reason, "attempt": attempt, "delay_ms": delay, "max_retries": 10}
}

func delayOf(t *testing.T, ev map[string]any) any {
	t.Helper()
	raw, _ := json.Marshal(ev)
	var v any
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.UseNumber()
	if err := d.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return New().Value(v).(map[string]any)["delay_ms"]
}

// Every delay the curve can produce for an attempt reads the same, so two
// runs of one system, and the old and the new system, compare equal.
func TestRetryDelayWithinTheCurveIsOneValue(t *testing.T) {
	for _, tt := range []struct{ attempt, base int }{{1, 500}, {2, 1000}, {3, 2000}, {7, 32000}, {8, 32000}, {10, 32000}} {
		want := delayOf(t, retryEvent("request_failed", tt.attempt, tt.base))
		if want != backoffInRange {
			t.Fatalf("attempt %d, delay %d (the base): %v", tt.attempt, tt.base, want)
		}
		for _, d := range []int{tt.base, tt.base + tt.base/8, tt.base + tt.base/4} {
			if got := delayOf(t, retryEvent("request_failed", tt.attempt, d)); got != want {
				t.Errorf("attempt %d, delay %d: %v, want %v", tt.attempt, d, got, want)
			}
		}
	}
}

// A delay off the curve is a behaviour change (a Retry-After honoured, a
// different base or cap), so it stays the number it is.
func TestRetryDelayOffTheCurveCompares(t *testing.T) {
	for _, tt := range []struct{ attempt, delay int }{
		{1, 499}, {1, 626}, {1, 1000}, {1, 2000}, {2, 500}, {2, 1251}, {7, 40001}, {9, 40001}, {9, 31999}, {1, 0},
	} {
		got := delayOf(t, retryEvent("request_failed", tt.attempt, tt.delay))
		if got == backoffInRange {
			t.Errorf("attempt %d, delay %d is off the curve and was taken for one", tt.attempt, tt.delay)
		}
		if fmt.Sprint(got) != fmt.Sprint(tt.delay) {
			t.Errorf("attempt %d, delay %d became %v", tt.attempt, tt.delay, got)
		}
	}
}

// Only a request_failed retry has a jittered wait; another reason's
// delay_ms is a number to compare.
func TestOtherRetryReasonsKeepTheirDelay(t *testing.T) {
	if got := delayOf(t, retryEvent("machine_disconnected", 1, 500)); fmt.Sprint(got) != "500" {
		t.Errorf("machine_disconnected delay became %v", got)
	}
	if got := delayOf(t, map[string]any{"reason": "request_failed", "delay_ms": 500}); fmt.Sprint(got) != "500" {
		t.Errorf("a retry with no attempt: %v", got)
	}
}
