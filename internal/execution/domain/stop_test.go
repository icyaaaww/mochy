package domain

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// TestStopped: every reason is ErrStopped, through wrapping and as a ctx
// cause, and StopReasonOf reads it back; other errors are neither.
func TestStopped(t *testing.T) {
	for _, r := range []StopReason{StopUser, StopModel, StopDeleted, StopParent, StopSuperseded} {
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(Stopped(r))
		for _, err := range []error{Stopped(r), fmt.Errorf("x: %w", Stopped(r)), context.Cause(ctx)} {
			if !errors.Is(err, ErrStopped) {
				t.Errorf("%s: %v is not ErrStopped", r, err)
			}
			if got := StopReasonOf(err); got != r {
				t.Errorf("StopReasonOf(%v) = %q, want %q", err, got, r)
			}
		}
	}
	for _, err := range []error{nil, context.Canceled, errors.New("stopped")} {
		if errors.Is(err, ErrStopped) {
			t.Errorf("%v is ErrStopped", err)
		}
		if got := StopReasonOf(err); got != "" {
			t.Errorf("StopReasonOf(%v) = %q, want none", err, got)
		}
	}
}
