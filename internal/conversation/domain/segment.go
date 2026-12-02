package domain

// SegmentView is the committed compaction in effect on a folded path:
// Summary stands in for the path from its start through UpTo, a node or a
// context entry. ID is "branch:seq" of the segment's own entry.
type SegmentView struct {
	ID      string
	UpTo    NodeRef
	Summary string
}
