package app_test

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// Concurrent admissions on a busy branch never queue past the inbox's
// bound: the branch row orders them, as the old session lock did. Only
// PG runs them concurrently; SQLite's one writer already orders them.
// The inbox is filled to a few places short of the bound first, and
// twice as many racers contend for those: every admission waits for the
// branch row behind the ones before it, all within one Tx bound, so
// racing for every place would test how long that line may grow rather
// than the bound. Several open places keep two racers that read the same
// count likely, which a missing lock lets both insert past the bound.
func TestConcurrentQueueKeepsInboxBound(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		first := admitNew(t, d, "0")
		const open, n = 4, 8
		for i := range inboxdomain.MaxPending - open {
			p := plan(t, fmt.Sprintf("p%02d", i), rundomain.ExistingBranch(first.Branch), first.Tree, first.Branch)
			if _, err := d.Stores.Admit(ctx, p); err != nil {
				t.Fatalf("filling admission %d: %v", i, err)
			}
		}
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			p := plan(t, fmt.Sprintf("q%02d", i), rundomain.ExistingBranch(first.Branch), first.Tree, first.Branch)
			wg.Go(func() { _, errs[i] = d.Stores.Admit(ctx, p) })
		}
		wg.Wait()
		queued := 0
		for i, err := range errs {
			switch {
			case err == nil:
				queued++
			case !errors.Is(err, inboxdomain.ErrInboxFull):
				t.Fatalf("admission %d: %v", i, err)
			}
		}
		if got := queue(t, d, first.Branch); queued != open || got != inboxdomain.MaxPending {
			t.Fatalf("%d racers queued, inbox holds %d; want %d and %d", queued, got, open, inboxdomain.MaxPending)
		}
	})
}
