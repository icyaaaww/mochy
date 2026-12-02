package loop

import (
	"fmt"
	"slices"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// CompileInput is the sole input to the pure CompileContext compiler.
// Structurally it holds no Catalog, World, DB, Presets, Skills, or Clock.
// Entries is the timeline: the path's nodes and context entries. Cut, when
// positive and less than len(Entries), compiles the historical body over
// Entries[:Cut] (for compaction summarization) while always compiling the
// header from the full path's active Epoch/Deltas so the summary request aligns
// with the warm prefix cache of the overflowing turn.
type CompileInput struct {
	Entries   []wire.PathEntry
	Segment   *convdomain.SegmentView
	Snapshots map[string]wire.ToolSnapshot
	Cut       int
}

// CompiledPlan is the deterministic, pure-Go request plan compiled from
// committed history and content-addressed tool snapshots.
type CompiledPlan struct {
	EpochID          wire.NodeRef
	Instructions     string
	InstructionsHash string
	MemoryFragments  []string
	Tools            []wire.ToolSnapshot
	ToolsHash        [32]byte
	Segment          *convdomain.SegmentView
	Body             []Shown
	HeaderHash       [32]byte
	PrefixHashes     [][32]byte
}

// CompileContext is a 100% pure compiler over the committed timeline, the
// active compaction segment (if any), and CAS tool snapshots. Setting Cut
// compiles the exact historical context at Cut for compaction summarization
// with full prefix cache reuse and consistent HeaderHash/PrefixHashes.
func CompileContext(in CompileInput) (CompiledPlan, error) {
	body := in.Entries
	if in.Cut > 0 && in.Cut < len(in.Entries) {
		body = in.Entries[:in.Cut]
	}
	folded := FoldContext(in.Entries)
	tools := make([]wire.ToolSnapshot, 0, len(folded.Tools))
	for _, ref := range folded.Tools {
		snap, ok := in.Snapshots[ref.Hash]
		if !ok {
			return CompiledPlan{}, fmt.Errorf("%w: tool %q hash %q", ErrMissingToolSnapshot, ref.Name, ref.Hash)
		}
		tools = append(tools, snap)
	}
	items := make([]PlanItem, len(body))
	for i, e := range body {
		items[i] = PlanItemOf(e)
	}
	mc := PlanModel(items, in.Segment)
	plan := CompiledPlan{
		EpochID:          folded.EpochID,
		Instructions:     folded.Instructions,
		InstructionsHash: folded.InstructionsHash,
		MemoryFragments:  slices.Clone(folded.MemoryFragments),
		Tools:            tools,
		ToolsHash:        HashTools(tools),
		Segment:          mc.Segment,
		Body:             mc.Body,
	}
	plan.HeaderHash, plan.PrefixHashes = CanonicalPrefixHash(plan, body)
	return plan, nil
}
