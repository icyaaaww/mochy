package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
)

// RestoredState is one owner's legacy pipeline state imported from v0.
type RestoredState struct {
	Owner                     kernel.OwnerID
	Threads                   []Thread
	Outputs                   []RestoredOutput
	Watermarks                map[string]int64
	MaxThreadCount, NotBefore int64
	Files                     map[string][]byte
}

// RestoredOutput is one legacy stage-1 output row.
type RestoredOutput struct {
	ThreadID                string
	SourceUpdatedAt         int64
	RawMemory, Summary      string
	Slug                    *string
	GeneratedAt             int64
	UsageCount, LastUsage   *int64
	Selected                int64
	SelectedSourceUpdatedAt *int64
}

// Restore writes restored legacy states and files as the previous release
// keeps them, closes their disabled branches in memory_cursors, clears
// memory_card_stats ONLY for actually imported/replaced card paths, marks
// legacy migration pending, and enqueues an idempotent KindRefresh when a work
// queue is wired.
type Restore struct {
	tx    txRepos
	cloud Cloud
	work  *workapp.Queue
	clock kernel.Clock
}

func NewRestore(db store.DB, b Binder, c Cloud) *Restore {
	return &Restore{tx: txRepos{db, b}, cloud: c}
}

// WithWork attaches an optional work queue and clock so Restore schedules an
// idempotent KindRefresh after writing restored files.
func (u *Restore) WithWork(q *workapp.Queue, clk kernel.Clock) *Restore {
	u.work, u.clock = q, clk
	return u
}

func (u *Restore) Do(ctx context.Context, s RestoredState) error {
	const scope = domain.DefaultScopeID
	paths := make([]string, 0, len(s.Files))
	for p := range s.Files {
		paths = append(paths, p)
	}
	slices.Sort(paths)

	now := time.Unix(0, 0).UTC()
	if u.clock != nil {
		now = u.clock.Now()
	}
	// Step 1: persist legacy DB rows and close disabled threads. Do not clear
	// card stats or mark restorePendingKey until files are written so a failed
	// file write never wipes existing stats prematurely and a concurrent worker
	// never clears restorePendingKey before all files finish landing.
	err := u.tx.do(ctx, func(r Repos) error {
		// The scope lock comes first, as in Reset, so the two never deadlock.
		if err := r.V2.LockScope(s.Owner, scope); err != nil {
			return err
		}
		if err := r.State.LockUser(s.Owner); err != nil {
			return err
		}
		if err := r.State.Restore(s); err != nil {
			return err
		}
		for _, th := range s.Threads {
			if legacyClosed(th) {
				if _, err := r.V2.MarkCursorClosed(s.Owner, scope, th.Branch); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Step 2: write files and record ONLY actually written card paths.
	var writtenCards []string
	for _, p := range paths {
		if err := u.cloud.Write(ctx, s.Owner, p, s.Files[p], ""); err != nil {
			if errors.Is(err, ErrConflict) {
				if cur, _, rerr := u.cloud.Read(ctx, s.Owner, p); rerr == nil && bytes.Equal(cur, s.Files[p]) {
					if domain.IsCardRelPath(p) {
						writtenCards = append(writtenCards, p)
					}
					continue
				}
			}
			return fmt.Errorf("memory: restore %s: %w", p, err)
		}
		if domain.IsCardRelPath(p) {
			writtenCards = append(writtenCards, p)
		}
	}
	// Step 3: atomically clear stats for actually written cards, publish
	// restorePendingKey + re-check markers, and enqueue KindRefresh when wired.
	return u.tx.db.InTx(ctx, func(txCtx context.Context, tx store.Tx) error {
		r := u.tx.b(tx)
		if err := r.V2.LockScope(s.Owner, scope); err != nil {
			return err
		}
		if len(writtenCards) > 0 {
			if err := r.V2.DeleteCardStatsForPaths(s.Owner, scope, writtenCards, time.Time{}); err != nil {
				return err
			}
		}
		if _, err := r.V2.MarkMigrated(s.Owner, scope, restorePendingKey, now); err != nil {
			return err
		}
		if err := r.V2.UnmarkMigrated(s.Owner, scope, legacyCheckedKey); err != nil {
			return err
		}
		if err := r.V2.UnmarkMigrated(s.Owner, scope, disabledForksCheckedKey); err != nil {
			return err
		}
		if u.work == nil || u.clock == nil {
			return nil
		}
		epoch, err := r.V2.GetResetEpoch(s.Owner, scope)
		if err != nil {
			return err
		}
		return scheduleWorkKeyTx(txCtx, tx, u.work, KindRefresh, refreshKey(s.Owner, scope, epoch),
			Task{Owner: s.Owner, ScopeID: scope, Epoch: epoch}, u.clock.Now())
	})
}
