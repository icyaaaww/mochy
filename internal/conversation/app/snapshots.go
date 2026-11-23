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
// snapshot hash referenced by any ContextEpoch or ContextDelta node on nodes.
// Collecting across the entire path ensures Reconciler can recover pre-compaction
// CAS snapshots on fork_uncompacted or compaction Re-bake.
func collectSnapshotHashes(nodes []wire.PathNode) []string {
	seen := map[string]struct{}{}
	for _, pn := range nodes {
		addNodeSnapshotHashes(seen, pn.Node)
	}
	return sortedHashSet(seen)
}

func collectSnapshotHashesFromEntries(entries []wire.Entry) []string {
	seen := map[string]struct{}{}
	for _, e := range entries {
		if n, ok := e.(wire.Node); ok {
			addNodeSnapshotHashes(seen, n)
		}
	}
	return sortedHashSet(seen)
}

func addNodeSnapshotHashes(seen map[string]struct{}, n wire.Node) {
	if ep := n.ContextEpoch; ep != nil {
		for _, ref := range ep.Tools {
			if ref.Hash != "" {
				seen[ref.Hash] = struct{}{}
			}
		}
	}
	if d := n.ContextDelta; d != nil {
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
