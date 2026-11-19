package app

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// Bounds of one purge Tx: up to PurgeTrees trees and PurgeEntries log
// entries, so a Tx stays well inside store MaxTxDuration however long a
// deleted conversation was.
const (
	PurgeTrees   = 16
	PurgeEntries = 1000
)

// Purged is what one PurgeDeletedIn did. Dropped are the branches whose
// rows went; their rows in other contexts are the caller's to drop in the
// same Tx.
type Purged struct {
	Dropped []kernel.BranchID
	Entries int
	Trees   int
	Times   int
}

// Progress reports whether the round changed anything; a round that did
// not finds nothing due.
func (p Purged) Progress() bool {
	return len(p.Dropped) > 0 || p.Entries > 0 || p.Trees > 0 || p.Times > 0
}

// PurgeDeletedIn is one round of the deleted-branch purge in r's Tx: for
// each tree with a branch due at now, by domain.PlanPurge,
// it cuts logs from the top and drops a branch once its log is empty,
// spending at most PurgeEntries entries. A tree whose plan the budget cut
// short keeps its schedule and is due again in the next round; one whose
// plan finished gets its new schedule.
func PurgeDeletedIn(ctx context.Context, r Repos, now time.Time) (Purged, error) {
	var out Purged
	due, err := r.Purges().Due(ctx, now, PurgeTrees)
	if err != nil {
		return out, err
	}
	budget := PurgeEntries
	for _, d := range due {
		if budget <= 0 {
			break
		}
		m, _, err := r.Branches().Map(ctx, d.Tree)
		if err != nil {
			return out, err
		}
		plan := domain.PlanPurge(m, d.Deleted, now)
		done, err := purgeTree(ctx, r, plan, &budget, &out)
		if err != nil || !done {
			return out, err
		}
		if plan.DropTree {
			if err := r.Purges().DropTree(ctx, plan.Tree); err != nil {
				return out, err
			}
			out.Trees++
		}
		if err := r.Purges().Schedule(ctx, plan.Times); err != nil {
			return out, err
		}
		out.Times += len(plan.Times)
	}
	return out, nil
}

// purgeTree runs plan's steps within budget, dropping each branch whose
// log it emptied; done is false when the budget ran out first.
func purgeTree(ctx context.Context, r Repos, plan domain.PurgePlan, budget *int, out *Purged) (bool, error) {
	var drop []kernel.BranchID
	done := true
	for _, s := range plan.Steps {
		cut, head, err := r.Purges().Cut(ctx, s.Branch, s.Keep, *budget)
		if err != nil {
			return false, err
		}
		*budget -= cut
		out.Entries += cut
		if head > s.Keep {
			done = false
			break
		}
		if s.Drop {
			drop = append(drop, s.Branch)
		}
	}
	if err := r.Purges().Drop(ctx, plan.Tree, drop); err != nil {
		return false, err
	}
	out.Dropped = append(out.Dropped, drop...)
	return done, nil
}
