package app

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/msg/wire"
)

// PutSnapshots persists immutable content-addressed tool snapshots inside the
// caller's Tx (INSERT ... ON CONFLICT (hash) DO NOTHING). An empty slice is a
// no-op.
func PutSnapshots(ctx context.Context, r Repos, snaps []wire.ToolSnapshot, now time.Time) error {
	if len(snaps) == 0 {
		return nil
	}
	for i, s := range snaps {
		if s.Hash == "" || s.Name == "" {
			return fmt.Errorf("conversation: tool snapshot %d missing hash or name", i)
		}
	}
	return r.Snapshots().Put(ctx, snaps, now)
}

// collectSnapshotHashes returns the deduplicated, sorted list of every tool
// snapshot hash referenced by any context entry on the timeline, superseded
// nodes included: what is stored references them. Collecting across the
// entire path ensures Reconciler can recover pre-compaction CAS snapshots on
// fork_uncompacted or compaction Re-bake.
func collectSnapshotHashes(entries []wire.PathEntry) []string {
	seen := map[string]struct{}{}
	for _, e := range entries {
		addSnapshotHashes(seen, e.Entry)
	}
	return sortedHashSet(seen)
}

func collectSnapshotHashesFromEntries(entries []wire.Entry) []string {
	seen := map[string]struct{}{}
	for _, e := range entries {
		addSnapshotHashes(seen, e)
	}
	return sortedHashSet(seen)
}

func addSnapshotHashes(seen map[string]struct{}, e wire.Entry) {
	if ep, ok := wire.ContextEpochOf(e); ok {
		for _, ref := range ep.Tools {
			if ref.Hash != "" {
				seen[ref.Hash] = struct{}{}
			}
		}
	}
	if d, ok := wire.ContextDeltaOf(e); ok {
		for _, ref := range d.AddTools {
			if ref.Hash != "" {
				seen[ref.Hash] = struct{}{}
			}
		}
	}
}

func sortedHashSet(seen map[string]struct{}) []string {
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for h := range seen {
		out = append(out, h)
	}
	slices.Sort(out)
	return out
}
