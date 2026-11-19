package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// RestoredState is one owner's pipeline state as another system kept it:
// the sessions' memory rows, with their source ids, and the stage-1 and
// consolidation progress, times in unix seconds.
type RestoredState struct {
	Owner   kernel.OwnerID
	Threads []Thread
	Outputs []RestoredOutput
	// Watermarks are the stage-1 progress of each thread id.
	Watermarks map[string]int64
	// MaxThreadCount and NotBefore are the consolidation's readiness count
	// and pacing; no baseline is kept, so the next consolidation diffs
	// against the memory root as it finds it.
	MaxThreadCount, NotBefore int64
	// Files are the memory root's files by their path under it.
	Files map[string][]byte
}

// RestoredOutput is a stage-1 output row column for column.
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

// Restore writes restored pipeline states, each in one Tx under the
// owner's lock, then the memory root's files.
type Restore struct {
	tx    txRepos
	cloud Cloud
}

func NewRestore(db store.DB, b Binder, c Cloud) *Restore {
	return &Restore{tx: txRepos{db, b}, cloud: c}
}

func (u *Restore) Do(ctx context.Context, s RestoredState) error {
	err := u.tx.do(ctx, func(r Repos) error {
		if err := r.State.LockUser(s.Owner); err != nil {
			return err
		}
		return r.State.Restore(s)
	})
	if err != nil {
		return err
	}
	paths := make([]string, 0, len(s.Files))
	for p := range s.Files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		if err := u.cloud.Write(ctx, s.Owner, p, s.Files[p], ""); err != nil {
			return fmt.Errorf("memory: restore %s: %w", p, err)
		}
	}
	return nil
}
