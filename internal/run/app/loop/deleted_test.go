package loop_test

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/mochyai/mochy/internal/msg/wire"
	app "github.com/mochyai/mochy/internal/run/app/loop"
	domain "github.com/mochyai/mochy/internal/run/domain/loop"
)

// deletedBranch fails every write after the attempt's OpenStream with the
// branch deleted under the attempt: the first is the input claim when an
// input is queued, else the round commit. calls counts them.
func deletedBranch(h *harness, calls *atomic.Int32) {
	h.db = hookTx(func(n int) error {
		if n == 1 {
			return nil
		}
		calls.Add(1)
		return wire.ErrBranchDeleted
	})
}

// A round commit or an input claim that finds the branch deleted ends the
// attempt cancelled, at once and without error, so it is not retried
// (code:conversation#48, D-convapp-17).
func TestBranchDeletedEndsAttemptCancelled(t *testing.T) {
	t.Parallel()
	harnessesBoth(t, func(t *testing.T, newHarness harnessFactory) {
		for _, claim := range []bool{false, true} {
			h := newHarness(t, turn{text: "late", stop: "stop"})
			if claim {
				h.mem.AddInput("queued", 1)
			}
			var calls atomic.Int32
			deletedBranch(h, &calls)
			res, err := h.drive(context.Background(), false)
			if err != nil {
				t.Fatalf("claim %v: Drive = %v, want no error", claim, err)
			}
			if res.Kind != app.Stopped || res.Outcome.Kind != domain.OutcomeCancelled {
				t.Fatalf("claim %v: result %+v, want stopped cancelled", claim, res)
			}
			if n := calls.Load(); n != 1 {
				t.Errorf("claim %v: %d writes, want 1", claim, n)
			}
		}
	})
}
