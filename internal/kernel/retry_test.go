package kernel_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

func TestReadRetryDelay(t *testing.T) {
	for _, c := range []struct {
		failures int
		want     time.Duration
	}{
		{1, 250 * time.Millisecond},
		{2, 500 * time.Millisecond},
		{3, time.Second},
		{6, 8 * time.Second},
		{7, kernel.ReadRetryCap},
		{1 << 30, kernel.ReadRetryCap},
	} {
		if got := kernel.ReadRetryDelay(c.failures); got != c.want {
			t.Errorf("ReadRetryDelay(%d) = %v, want %v", c.failures, got, c.want)
		}
	}
	prev := time.Duration(0)
	for n := 1; n <= 40; n++ {
		d := kernel.ReadRetryDelay(n)
		if d < prev || d <= 0 || d > kernel.ReadRetryCap {
			t.Fatalf("ReadRetryDelay(%d) = %v after %v: want a positive, non-decreasing delay up to the cap", n, d, prev)
		}
		prev = d
	}
}

func TestRetryConflict(t *testing.T) {
	conflict := errors.New("version conflict")
	wrapped := fmt.Errorf("saving: %w", conflict)
	other := errors.New("write failed")
	for _, tc := range []struct {
		name    string
		results []error
	}{
		{"success", []error{nil}},
		{"recover", []error{wrapped, nil}},
		{"other failure", []error{conflict, other}},
		{"exhausted", []error{conflict, conflict, wrapped}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			err := kernel.RetryConflict(3, conflict, func() error {
				calls++
				return tc.results[calls-1]
			})
			if calls != len(tc.results) || err != tc.results[len(tc.results)-1] {
				t.Fatalf("attempts = %d, err = %v, want sequence %v", calls, err, tc.results)
			}
		})
	}
}
