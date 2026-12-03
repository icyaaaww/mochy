package wire

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// lateRuns misses the run on its first ByAdmitKey, then runs admit: the
// admission commits between the stop's lookup and the rest of the stop.
type lateRuns struct {
	runapp.RunStore
	once  sync.Once
	admit func()
}

func (l *lateRuns) ByAdmitKey(ctx context.Context, o kernel.OwnerID, k rundomain.AdmitKey) (*rundomain.Record, error) {
	missed := false
	l.once.Do(func() { missed = true; l.admit() })
	if missed {
		return nil, nil
	}
	return l.RunStore.ByAdmitKey(ctx, o, k)
}

// A run admitted after the stop's lookup is stopped by the user, not left
// running with its first turn withdrawn.
func TestStopByKeyRunAdmittedDuringStop(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		r := newKeyRig(t, db)
		var run runapp.AdmitOutput
		late := &lateRuns{RunStore: r.s.Runs, admit: func() {
			var err error
			if run, err = r.newTree(t, "k1"); err != nil {
				t.Fatal(err)
			}
		}}
		stop := runapp.NewStopByKey(late, inboxapp.NewWithdrawItem(r.s.inboxTx).Do, r.s.Exec)
		if err := stop.Do(t.Context(), keyOwner, "k1"); err != nil {
			t.Fatal(err)
		}
		if e := r.exec(t, run.Exec); e.CancelReason() != execdomain.UserStop {
			t.Fatalf("root %s reason %q, want the user's stop", e.State(), e.CancelReason())
		}
	})
}

// A stop racing a queue-only send under the same key always wins one way:
// the send is refused and wrote nothing, or its turn ends withdrawn.
func TestStopByKeyRacesQueuedSend(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		r := newKeyRig(t, db)
		run, err := r.newTree(t, "busy")
		if err != nil {
			t.Fatal(err)
		}
		for i := range 20 {
			key := rundomain.AdmitKey(fmt.Sprintf("q%d", i))
			var wg sync.WaitGroup
			var sendErr, stopErr error
			wg.Add(2)
			go func() {
				defer wg.Done()
				_, sendErr = r.admit.Send(t.Context(), keyOwner, runapp.SendInput{Branch: run.Branch, Key: key, Message: hi()})
			}()
			go func() {
				defer wg.Done()
				stopErr = r.stop.Do(t.Context(), keyOwner, key)
			}()
			wg.Wait()
			if stopErr != nil {
				t.Fatalf("%s: stop = %v", key, stopErr)
			}
			switch {
			case errors.Is(sendErr, rundomain.ErrRunCancelled):
				if r.hasItem(t, inboxdomain.IdempotencyKey(key)) {
					t.Fatalf("%s: a refused send left its turn", key)
				}
			case sendErr != nil:
				t.Fatalf("%s: send = %v", key, sendErr)
			default:
				if st := r.item(t, inboxdomain.IdempotencyKey(key)).State(); st != inboxdomain.StateWithdrawn {
					t.Fatalf("%s: queued turn %s after a 204 stop, want withdrawn", key, st)
				}
			}
		}
	})
}

func (r *keyRig) hasItem(t *testing.T, key inboxdomain.IdempotencyKey) bool {
	t.Helper()
	found := true
	inboxTx(t, r.s.DB, r.s.Inbox, func(ctx context.Context, rp inboxapp.Repos) error {
		_, _, err := rp.Items.Get(ctx, inboxdomain.ItemIDFor("o1", key))
		if errors.Is(err, inboxapp.ErrNotFound) {
			found = false
			return nil
		}
		return err
	})
	return found
}
