package wire

import (
	"context"
	"errors"
	"testing"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// count is the number of rows in table.
func (r *keyRig) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	err := r.s.DB.Read(t.Context(), func(_ context.Context, rh store.Snapshot) error {
		q := query.Of(rh)

		return q.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n)
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// A run stopped by its key before it starts is never admitted: stopping
// twice, then posting under the key, gives ErrRunCancelled and writes no
// run, no inbox item and no work item.
func TestStopByKeyBeforeStart(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		r := newKeyRig(t, db)
		for range 2 {
			if err := r.stop.Do(t.Context(), keyOwner, "k1"); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := r.newTree(t, "k1"); !errors.Is(err, rundomain.ErrRunCancelled) {
			t.Fatalf("admission after the stop = %v, want ErrRunCancelled", err)
		}
		for _, table := range []string{"execution_runs", "inbox_items", "work_items"} {
			if n := r.count(t, table); n != 0 {
				t.Errorf("%s holds %d rows after a stopped admission", table, n)
			}
		}
		if _, err := r.newTree(t, "k2"); err != nil {
			t.Fatalf("another key is not stopped: %v", err)
		}
	})
}

// A stop by the key of an admitted run cancels its root as the user's
// stop; a receipt queued on the busy branch is withdrawn; one already
// delivered into the running run is ErrReceiptDelivered and the run goes
// on.
func TestStopByKeyOfRunAndReceipts(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		r := newKeyRig(t, db)
		run, err := r.newTree(t, "k1")
		if err != nil {
			t.Fatal(err)
		}
		if run.Exec != rundomain.UserRootExec("o1", "k1") {
			t.Fatalf("root exec %s, want the one derived from the key", run.Exec)
		}
		send := func(key rundomain.AdmitKey) {
			out, err := r.admit.Send(t.Context(), keyOwner, runapp.SendInput{Branch: run.Branch, Key: key, Message: hi()})
			if err != nil || !out.Queued {
				t.Fatalf("send %s = %+v, %v; want queued", key, out, err)
			}
		}
		send("k2")
		send("k3")
		inboxTx(t, db, r.s.Inbox, func(ctx context.Context, rp inboxapp.Repos) error {
			id := inboxdomain.ItemIDFor("o1", "k3")
			it, ver, err := rp.Items.Get(ctx, id)
			if err != nil {
				return err
			}
			if err := it.Claim(run.Run, inboxdomain.Admission); err != nil {
				return err
			}
			return rp.Items.Save(ctx, it, ver)
		})
		if err := r.stop.Do(t.Context(), keyOwner, "k2"); err != nil {
			t.Fatalf("stop of a queued receipt: %v", err)
		}
		if st := r.item(t, "k2").State(); st != inboxdomain.StateWithdrawn {
			t.Fatalf("queued receipt %s, want withdrawn", st)
		}
		if err := r.stop.Do(t.Context(), keyOwner, "k3"); !errors.Is(err, rundomain.ErrReceiptDelivered) {
			t.Fatalf("stop of a delivered receipt = %v, want ErrReceiptDelivered", err)
		}
		if e := r.exec(t, run.Exec); e.State() != execdomain.StateLive {
			t.Fatalf("run %s after the 409, want it running", e.State())
		}
		if err := r.stop.Do(t.Context(), keyOwner, "k1"); err != nil {
			t.Fatal(err)
		}
		if e := r.exec(t, run.Exec); e.CancelReason() != execdomain.UserStop {
			t.Fatalf("root reason %q, want the user's stop", e.CancelReason())
		}
	})
}

func (r *keyRig) exec(t *testing.T, id kernel.ExecID) *execdomain.Execution {
	t.Helper()
	var e *execdomain.Execution
	if err := r.s.DB.InTx(t.Context(), func(_ context.Context, tx store.Tx) (err error) {
		u := r.s.ExecStore.Bind(tx)
		e, _, err = u.Executions().Get(t.Context(), id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return e
}
