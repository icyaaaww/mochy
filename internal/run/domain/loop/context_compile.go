package loop

import (
	"fmt"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// CompileInput is the sole input to the pure CompileContext compiler.
// Structurally it holds no Catalog, World, DB, Presets, Skills, or Clock.
// Entries is the timeline: the path's nodes and context entries. Cut, when
// positive and less than len(Entries), compiles the historical body over
// Entries[:Cut] (for compaction summarization) while always compiling the
// header and snapshot from the full path's current epoch so the summary
// request aligns with the warm prefix cache of the overflowing turn. Mode
// is the run's wire.ModeAgent or wire.ModeChat, "" read as agent.
type CompileInput struct {
	Entries               []wire.PathEntry
	Segment               *convdomain.SegmentView
	Snapshots             map[string]wire.ToolSnapshot
	Cut                   int
	Mode                  string
	HideMemory            bool
	LiveModelInstructions *string
}

// CompiledPlan is the deterministic, pure-Go request plan compiled from
// committed history and content-addressed tool snapshots. The request is
// the Instructions as system prompt, optional epoch-frozen ModelInstructions
// as developer prompt, then Snapshot, then the summary of Segment, then Body.
type CompiledPlan struct {
	EpochID               wire.NodeRef
	HeaderCutIndex        int
	Instructions          string
	InstructionsHash      string
	ModelInstructions     string
	TailModelInstructions *string
	MemoryHidden          bool
	BaseSnapshotHash      [32]byte
	Snapshot              *Snapshot
	Tools                 []wire.ToolSnapshot
	ToolsHash             [32]byte
	Segment               *convdomain.SegmentView
	Body                  []Shown
	HeaderHash            [32]byte
	PrefixHashes          [][32]byte
}

// CompileContext is a 100% pure compiler over the committed timeline, the
// active compaction segment (if any), and CAS tool snapshots. Setting Cut
// compiles the exact historical context at Cut for compaction summarization
// with full prefix cache reuse and consistent HeaderHash/PrefixHashes. The
// current epoch is the one the full timeline folds; it shows as the
// snapshot unless it is bound to a segment the request does not show.
// A chat run's snapshot shows no memory, whatever the epoch holds: a chat
// is the model alone, and this one rule covers every request it sends
// (rounds and summaries) and every epoch, however it was opened, so a
// switch between agent and chat needs no new epoch.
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
	mc := PlanModel(items, in.Segment, folded.EpochIndex)
	plan := CompiledPlan{
		EpochID:           folded.EpochID,
		HeaderCutIndex:    folded.HeaderCutIndex,
		Instructions:      folded.Instructions,
		InstructionsHash:  folded.InstructionsHash,
		ModelInstructions: folded.EpochModelInstructions,
		Tools:             tools,
		ToolsHash:         HashTools(tools),
		Segment:           mc.Segment,
		Body:              mc.Body,
	}
	if in.Cut > 0 && in.Cut < len(in.Entries) {
		shownInstr := plan.ModelInstructions
		for _, s := range mc.Body {
			if s.Kind == ShowNode {
				if d, ok := wire.ContextDeltaOf(body[s.Index].Entry); ok && d.SetModelInstructions != nil {
					shownInstr = *d.SetModelInstructions
				}
			}
		}
		wantInstr := folded.ModelInstructions
		if in.LiveModelInstructions != nil {
			wantInstr = kernel.SanitizeText(*in.LiveModelInstructions)
		}
		if wantInstr != shownInstr {
			plan.TailModelInstructions = &wantInstr
		}
	}
	withMemory := in.Mode != wire.ModeChat && !in.HideMemory
	plan.MemoryHidden = !withMemory && folded.EpochHasMemory
	inEffect := ""
	if mc.Segment != nil {
		inEffect = mc.Segment.ID
	}
	if folded.HasEpoch && epochShown(folded.SegmentID, inEffect) {
		entry := in.Entries[folded.EpochIndex].Entry
		plan.Snapshot = snapshotOf(folded.EpochIndex, entry, withMemory)
		if withMemory && folded.EpochHasMemory {
			plan.BaseSnapshotHash = HashSnapshot(snapshotOf(folded.EpochIndex, entry, false))
		}
	}
	plan.HeaderHash, plan.PrefixHashes = CanonicalPrefixHash(plan, body)
	return plan, nil
}
