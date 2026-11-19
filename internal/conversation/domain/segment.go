package domain

import "github.com/mochyai/mochy/internal/kernel"

// SegmentView is the committed compaction in effect on a folded path, its
// end as a node id: Summary stands in for the path from its start through
// UpTo. ID is "branch:seq" of the segment's own entry.
type SegmentView struct {
	ID      string
	UpTo    kernel.NodeID
	Summary string
}
