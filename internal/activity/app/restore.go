package app

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
)

// RestoredRun is an ended run another system recorded on a branch, its
// last message, and whether the owner had read its result.
type RestoredRun struct {
	Branch    kernel.BranchID
	Run       kernel.RunID
	ClientRun string
	Outcome   domain.RunOutcome
	Stop      *wire.RunStop
	FinalNo   int64
	At        time.Time
	Read      bool
}

// RestoreRuns puts restored runs on their branches' entries, in the order
// given, as if each had started and ended there, and the owner's read
// marks after them: a branch is read through its runs up to the first
// unread one, and manually unread as marked.
type RestoreRuns struct{ tx txRepos }

func NewRestoreRuns(t Transactor, b Binder) *RestoreRuns { return &RestoreRuns{tx: txRepos{t, b}} }

func (u *RestoreRuns) Do(ctx context.Context, owner kernel.OwnerID, runs []RestoredRun, unread []kernel.BranchID) error {
	return u.tx.t.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		l := u.tx.b.Begin(tx)
		reads := map[kernel.BranchID]kernel.Seq{}
		ended := map[kernel.BranchID]kernel.Seq{}
		gap := map[kernel.BranchID]bool{}
		for _, r := range runs {
			l.Add(domain.RunStarted{Branch: r.Branch, Run: r.Run, ClientRun: r.ClientRun, At: r.At},
				domain.RunEnded{Branch: r.Branch, Run: r.Run, Outcome: r.Outcome, Stop: r.Stop, FinalNo: r.FinalNo})
			ended[r.Branch]++
			if !r.Read {
				gap[r.Branch] = true
			} else if !gap[r.Branch] {
				reads[r.Branch] = ended[r.Branch]
			}
		}
		if err := l.Flush(ctx); err != nil {
			return err
		}
		repos := u.tx.b(tx)
		marks := map[kernel.BranchID]bool{}
		for _, b := range unread {
			marks[b] = true
		}
		for b := range merge(reads, marks) {
			rc, rev, err := repos.Receipts.Get(ctx, owner, b)
			if err != nil {
				return err
			}
			next, _ := rc.Ack(reads[b])
			if marks[b] {
				next, _ = next.MarkUnread()
			}
			if next != rc {
				if err := repos.Receipts.Save(ctx, next, rev); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func merge(a map[kernel.BranchID]kernel.Seq, b map[kernel.BranchID]bool) map[kernel.BranchID]bool {
	out := map[kernel.BranchID]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}
