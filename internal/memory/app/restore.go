package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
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
// keeps them, and closes their disabled branches in memory_cursors. The next
// maintenance pass migrates the legacy files into global/ (MigrateLegacy), the
// one owner of that rule.
type Restore struct {
	tx    txRepos
	cloud Cloud
}

func NewRestore(db store.DB, b Binder, c Cloud) *Restore {
	return &Restore{tx: txRepos{db, b}, cloud: c}
}

func (u *Restore) Do(ctx context.Context, s RestoredState) error {
	const scope = domain.DefaultScopeID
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
