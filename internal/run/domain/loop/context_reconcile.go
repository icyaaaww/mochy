package loop

import (
	"slices"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// snapshotLayout is the first ContextLayout that pins the current epoch as a
// snapshot at the head of the request. Only pre-snapshot epochs (Layout < 1)
// trigger layout_upgrade; layout >= 1 receives new rules via tail ContextDelta.
const snapshotLayout = 1

// RebakeInput is the context passed to a pluggable RebakePolicy.
type RebakeInput struct {
	Folded       FoldedState
	Segment      *convdomain.SegmentView
	DesiredTools []wire.ToolSnapshot
	Instructions string
	Env          wire.EnvState
}

// RebakePolicy decides whether a non-mandatory Epoch re-bake should open.
// Returning ok=true forces OpenEpoch with the returned reason.
type RebakePolicy func(RebakeInput) (reason string, ok bool)

// NoRebake is the default RebakePolicy: it never forces an extra re-bake.
func NoRebake(RebakeInput) (string, bool) { return "", false }

// ScopeRebakePolicy triggers an Epoch re-bake when the active memory/storage
// scope changes (HostScope changes or mounted cloud SpaceID switches), when
// the run's agent loads another set of memory sections than the epoch was
// opened for, in any order, or when the epoch holds the memory guide for a
// run that can write files and this one cannot, or the other way round.
func ScopeRebakePolicy(in RebakeInput) (string, bool) {
	prev, live := in.Folded.CloudSpace, in.Env.CloudSpace
	if prev.HostScope != live.HostScope {
		return "memory_scope_changed", true
	}
	if !slices.Equal(in.Folded.MemorySections, normalizeSections(in.Env.MemorySections)) ||
		in.Folded.MemoryReadOnly != in.Env.MemoryReadOnly {
		return "memory_scope_changed", true
	}
	if live.Available && live.SpaceID != "" && prev.LastSpaceID != "" && prev.LastSpaceID != live.SpaceID {
		return "memory_scope_changed", true
	}
	return "", false
}

// LiveMemory is the memory a run of mode holds the branch to: the sections
// its agent loads and whether it cannot write files. A chat run reads no
// memory, so it keeps the epoch's: a switch between agent and chat opens no
// new epoch, and an epoch a chat run opens holds the memory, guide included,
// the agent runs around it see.
func LiveMemory(mode string, folded FoldedState, sections []string, readOnly bool) ([]string, bool) {
	if mode == wire.ModeChat {
		return slices.Clone(folded.MemorySections), folded.MemoryReadOnly
	}
	return sections, readOnly
}

// ReconcileInput is everything the pure-domain Reconciler needs to decide
// whether to open a new ContextEpoch, append a ContextDelta, or do nothing.
type ReconcileInput struct {
	Entries      []wire.PathEntry
	Segment      *convdomain.SegmentView
	Snapshots    map[string]wire.ToolSnapshot
	DesiredTools []wire.ToolSnapshot
	Instructions string
	// MemoryFragments are frozen into ContextEpoch.MemoryFragments when a new
	// Epoch opens. Delta and Noop paths ignore this field, so callers consult
	// NeedsEpoch before querying Epoch-only contributors.
	MemoryFragments []string
	Env             wire.EnvState
	// ReadCloudOff: Read, when it is among DesiredTools, cannot read space:/
	// in this run (it lacks the file tools), so no space:/ guidance is given.
	ReadCloudOff bool
	// CompactedSkills are live-loaded candidate skills (most recently invoked
	// first) considered for recovery when opening a ContextEpoch while a
	// compaction segment is in effect.
	CompactedSkills []CompactedSkill
	// LookupFallback looks up a live Catalog snapshot by tool name strictly for
	// legacy pre-Epoch history recovery when a visible tool_use call is outside
	// DesiredTools and has no prior Epoch/Delta ToolRef.
	LookupFallback func(name string) (wire.ToolSnapshot, bool)
	Policy         RebakePolicy
}

// sanitizeReconcileInput replaces NUL in the live values the reconciler
// compares with stored state, by the rule wire.SanitizedEntry stores an
// entry with: a NUL in a skill description, a preset or the instructions is
// then no change at every boundary. It runs before skill descriptions are
// truncated, as storing does. MemoryFragments are left to SanitizedEntry:
// they are frozen into a new epoch, never compared.
func sanitizeReconcileInput(in ReconcileInput) ReconcileInput {
	in.Instructions = kernel.SanitizeText(in.Instructions)
	in.Env = wire.SanitizedEnv(in.Env)
	return in
}

// ReconcileKind describes what Reconcile decided to commit.
type ReconcileKind int

const (
	ReconcileNoop ReconcileKind = iota
	ReconcileEpoch
	ReconcileDelta
)

// ReconcileResult is the pure output of Reconcile. When Kind != ReconcileNoop,
// Entry is the wire.ContextEpochEntry or wire.ContextDeltaEntry to commit and
// NewSnapshots are the ToolSnapshots that must be persisted to the CAS in the
// same boundary transaction.
type ReconcileResult struct {
	Kind         ReconcileKind
	Reason       string
	Entry        wire.Entry
	NewSnapshots []wire.ToolSnapshot
	Folded       FoldedState
}

// NeedsEpoch reports whether reconciling in against folded will open a new
// ContextEpoch and returns the EpochReason. Callers fold once, consult
// NeedsEpoch before querying Epoch-only live state (MemoryFragments), and
// invoke OpenEpoch or PlanDelta directly.
func NeedsEpoch(folded FoldedState, in ReconcileInput) (string, bool) {
	activeSeg, _ := activeSegmentOf(in.Entries, in.Segment)
	return needsEpoch(folded, activeSeg, in)
}

// OpenEpoch builds a new ContextEpoch entry for reason against folded and in.
func OpenEpoch(folded FoldedState, reason string, in ReconcileInput) ReconcileResult {
	in = sanitizeReconcileInput(in)
	activeSeg, segIdx := activeSegmentOf(in.Entries, in.Segment)
	return openEpoch(folded, activeSeg, segIdx, reason, in)
}

// PlanDelta diffs live state in in against folded within the active
// ContextEpoch, returning ReconcileNoop when nothing drifted.
func PlanDelta(folded FoldedState, in ReconcileInput) ReconcileResult {
	return reconcileDelta(folded, sanitizeReconcileInput(in))
}

func activeSegmentOf(entries []wire.PathEntry, seg *convdomain.SegmentView) (*convdomain.SegmentView, int) {
	if seg == nil || seg.UpTo == (wire.NodeRef{}) {
		return nil, -1
	}
	idx := slices.IndexFunc(entries, func(e wire.PathEntry) bool { return e.Ref == seg.UpTo })
	if idx < 0 {
		return nil, -1
	}
	return seg, idx
}

func needsEpoch(folded FoldedState, activeSeg *convdomain.SegmentView, in ReconcileInput) (string, bool) {
	if !folded.HasEpoch {
		if hasPriorModelTurn(in.Entries) {
			return wire.EpochReasonLegacyBaseline, true
		}
		return wire.EpochReasonInitial, true
	}
	currentSegID := ""
	if activeSeg != nil {
		currentSegID = activeSeg.ID
	}
	if folded.SegmentID != currentSegID {
		if currentSegID != "" {
			return wire.EpochReasonCompaction, true
		}
		return wire.EpochReasonForkUncompacted, true
	}
	if hasBreakingCompatChange(folded, in.DesiredTools, in.Snapshots) {
		return wire.EpochReasonCompatVersion, true
	}
	// After the compat check, whose epoch tells the model its tools
	// changed and records the current layout as well. Only pre-snapshot
	// epochs (layout 0) upgrade via a new epoch; layout >= 1 already
	// pins its snapshot at the head, and new system rules arrive via tail
	// ContextDelta.AddNotes so deploys never rewrite existing sessions.
	if folded.Layout < snapshotLayout {
		return wire.EpochReasonLayoutUpgrade, true
	}
	if in.Policy != nil {
		clean := sanitizeReconcileInput(in)
		if reason, ok := in.Policy(RebakeInput{
			Folded:       folded,
			Segment:      activeSeg,
			DesiredTools: clean.DesiredTools,
			Instructions: clean.Instructions,
			Env:          clean.Env,
		}); ok {
			if reason == "" {
				reason = "policy"
			}
			return reason, true
		}
	}
	return "", false
}

func hasPriorModelTurn(entries []wire.PathEntry) bool {
	for _, e := range entries {
		n, ok := e.Entry.(wire.Node)
		if !ok || n.Superseded {
			continue
		}
		if n.Role == wire.RoleAssistant || n.Role == wire.RoleTool {
			return true
		}
	}
	return false
}

func hasBreakingCompatChange(folded FoldedState, desired []wire.ToolSnapshot, snapshots map[string]wire.ToolSnapshot) bool {
	desiredByName := make(map[string]wire.ToolSnapshot, len(desired))
	for _, snap := range desired {
		desiredByName[snap.Name] = snap
	}
	for _, ref := range folded.Tools {
		live, active := desiredByName[ref.Name]
		if !active {
			continue
		}
		oldSnap, ok := snapshots[ref.Hash]
		if !ok {
			continue
		}
		if normCompatVersion(oldSnap.CompatVersion) != normCompatVersion(live.CompatVersion) {
			return true
		}
	}
	return false
}

func normCompatVersion(v int) int {
	if v <= 0 {
		return 1
	}
	return v
}

func openEpoch(folded FoldedState, activeSeg *convdomain.SegmentView, segIdx int, reason string, in ReconcileInput) ReconcileResult {
	start := 0
	currentSegID := ""
	if activeSeg != nil && segIdx >= 0 {
		start = segIdx + 1
		currentSegID = activeSeg.ID
	}

	inDesired := make(map[string]bool, len(in.DesiredTools))
	epochTools := make([]wire.ToolRef, 0, len(in.DesiredTools))
	var newSnaps []wire.ToolSnapshot
	seenSnap := map[string]bool{}
	addSnap := func(snap wire.ToolSnapshot) {
		if snap.Hash == "" || seenSnap[snap.Hash] {
			return
		}
		seenSnap[snap.Hash] = true
		newSnaps = append(newSnaps, snap)
	}
	for _, snap := range in.DesiredTools {
		if inDesired[snap.Name] {
			continue
		}
		inDesired[snap.Name] = true
		epochTools = append(epochTools, wire.ToolRef{Name: snap.Name, Hash: snap.Hash})
		addSnap(snap)
	}

	// Preserve any tool called in visible history that is not in DesiredTools
	// at the tail of Tools and mark it disabled, avoiding orphan tool_use 400s.
	keptCalls := visibleToolCallNames(in.Entries[start:])
	var disabledTools []string
	for _, name := range keptCalls {
		if inDesired[name] {
			continue
		}
		if ref, ok := folded.HistoricalTools[name]; ok {
			epochTools = append(epochTools, ref)
			disabledTools = append(disabledTools, name)
			continue
		}
		if in.LookupFallback != nil {
			if snap, ok := in.LookupFallback(name); ok {
				epochTools = append(epochTools, wire.ToolRef{Name: snap.Name, Hash: snap.Hash})
				addSnap(snap)
				disabledTools = append(disabledTools, name)
			}
		}
	}

	cloudActive := hasActiveCloudSurface(inDesired)
	readCloud := inDesired[toolsdomain.ToolRead] && !in.ReadCloudOff
	var cs wire.CloudSpaceState
	if cloudActive {
		cs = nextCloudSpace(in.Env.CloudSpace, folded.CloudSpace, inDesired[toolsdomain.ToolRead] && in.ReadCloudOff)
	} else if folded.CloudSpace.LastSpaceID != "" || in.Env.CloudSpace.HostScope != "" {
		cs = wire.CloudSpaceState{
			LastSpaceID: folded.CloudSpace.LastSpaceID,
			HostScope:   in.Env.CloudSpace.HostScope,
		}
	}
	webMonth := ""
	if inDesired[toolsdomain.ToolWebSearch] {
		webMonth = in.Env.WebMonth
	}
	var skills []wire.SkillSummary
	if inDesired[toolsdomain.ToolActivateSkill] {
		skills = normalizeSkills(in.Env.Skills)
	}
	var savedAgents []wire.PresetSummary
	if inDesired[ToolAgent] {
		savedAgents = normalizePresets(in.Env.SavedAgents)
	}
	var imageModels []wire.ImageModelSummary
	if inDesired[toolsdomain.ToolGenerateImage] {
		imageModels = normalizeImageModels(in.Env.ImageModels)
	}
	env := wire.EnvState{
		Skills:         skills,
		SavedAgents:    savedAgents,
		ImageModels:    imageModels,
		CloudSpace:     cs,
		WebMonth:       webMonth,
		MemorySections: normalizeSections(in.Env.MemorySections),
		MemoryReadOnly: in.Env.MemoryReadOnly,
	}
	var memFrags []string
	for _, frag := range in.MemoryFragments {
		if frag != "" {
			memFrags = append(memFrags, frag)
		}
	}
	var (
		plannedRecovered []PlannedRecoveredSkill
		omittedRecovered []string
		wireRecovered    []wire.RecoveredSkill
	)
	// Every epoch under a segment carries the segment's recovered skills,
	// whatever opened it: only the current epoch shows, so an epoch that
	// left them to an earlier one would lose them.
	if activeSeg != nil && inDesired[toolsdomain.ToolActivateSkill] && len(in.CompactedSkills) > 0 {
		plannedRecovered, omittedRecovered = PlanRecoveredSkills(in.Entries[start:], in.CompactedSkills)
		if len(plannedRecovered) > 0 {
			wireRecovered = make([]wire.RecoveredSkill, len(plannedRecovered))
			for i, s := range plannedRecovered {
				wireRecovered[i] = wire.RecoveredSkill{
					Name:        s.Name,
					ContentHash: s.ContentHash,
					Truncated:   s.Truncated,
				}
			}
		}
	}
	ep := wire.ContextEpoch{
		SegmentID:        currentSegID,
		Tools:            epochTools,
		DisabledTools:    disabledTools,
		Instructions:     in.Instructions,
		InstructionsHash: wire.InstructionsHash(in.Instructions),
		MemoryFragments:  memFrags,
		Env:              env,
		Notes:            desiredNotes(len(epochTools) > 0),
		Reason:           reason,
		RecoveredSkills:  wireRecovered,
		Layout:           ContextLayout,
	}
	prevCS, schemasUpdated := carriedNotes(in.Entries[start:], folded.CloudSpace, cs)
	schemasUpdated = schemasUpdated || reason == wire.EpochReasonCompatVersion
	rendered := renderEpochText(ep, plannedRecovered, omittedRecovered, prevCS, readCloud, cloudActive, schemasUpdated)
	return ReconcileResult{
		Kind:         ReconcileEpoch,
		Reason:       reason,
		Entry:        wire.ContextEpochEntry{ContextEpoch: ep, Text: rendered},
		NewSnapshots: newSnaps,
		Folded:       foldWithNext(folded, ep, len(in.Entries), rendered),
	}
}

func reconcileDelta(folded FoldedState, in ReconcileInput) ReconcileResult {
	var delta wire.ContextDelta
	var newSnaps []wire.ToolSnapshot
	seenSnap := map[string]bool{}

	declared := make(map[string]bool, len(folded.Tools))
	for _, ref := range folded.Tools {
		declared[ref.Name] = true
	}
	desired := make(map[string]bool, len(in.DesiredTools))
	for _, snap := range in.DesiredTools {
		if desired[snap.Name] {
			continue
		}
		desired[snap.Name] = true
		if !declared[snap.Name] {
			delta.AddTools = append(delta.AddTools, wire.ToolRef{Name: snap.Name, Hash: snap.Hash})
			if snap.Hash != "" && !seenSnap[snap.Hash] {
				seenSnap[snap.Hash] = true
				newSnaps = append(newSnaps, snap)
			}
		} else if folded.DisabledTools[snap.Name] {
			delta.EnableTools = append(delta.EnableTools, snap.Name)
		}
	}
	for _, ref := range folded.Tools {
		if !desired[ref.Name] && !folded.DisabledTools[ref.Name] {
			delta.DisableTools = append(delta.DisableTools, ref.Name)
		}
	}

	newInstrHash := wire.InstructionsHash(in.Instructions)
	if in.Instructions != folded.Instructions || newInstrHash != folded.InstructionsHash {
		s := in.Instructions
		delta.SetInstructions = &s
		delta.InstructionsHash = newInstrHash
	}

	if desired[toolsdomain.ToolActivateSkill] {
		delta.SkillsAdded, delta.SkillsUpdated, delta.SkillsRemoved = diffSkills(folded.Skills, normalizeSkills(in.Env.Skills))
	}
	if desired[ToolAgent] {
		delta.AgentsAdded, delta.AgentsUpdated, delta.AgentsRemoved = diffPresets(folded.SavedAgents, normalizePresets(in.Env.SavedAgents))
	}
	if desired[toolsdomain.ToolGenerateImage] {
		delta.ImageModelsAdded, delta.ImageModelsUpdated, delta.ImageModelsRemoved = diffImageModels(folded.ImageModels, normalizeImageModels(in.Env.ImageModels))
	}

	readCloud := desired[toolsdomain.ToolRead] && !in.ReadCloudOff
	if hasActiveCloudSurface(desired) {
		nextCS := nextCloudSpace(in.Env.CloudSpace, folded.CloudSpace, desired[toolsdomain.ToolRead] && in.ReadCloudOff)
		if nextCS != folded.CloudSpace {
			csCopy := nextCS
			delta.CloudSpace = &csCopy
		}
	}
	if desired[toolsdomain.ToolWebSearch] && folded.WebMonth == "" && in.Env.WebMonth != "" {
		delta.WebMonth = in.Env.WebMonth
	}

	hasTools := len(folded.Tools) > 0 || len(delta.AddTools) > 0
	for _, id := range desiredNotes(hasTools) {
		if !folded.Notes[id] {
			delta.AddNotes = append(delta.AddNotes, id)
		}
	}
	if isDeltaEmpty(delta) {
		return ReconcileResult{Kind: ReconcileNoop, Folded: cloneFolded(folded)}
	}
	nextFolded := cloneFolded(folded)
	applyContextDelta(&nextFolded, delta)
	needReadCloudHint := !folded.ReadCloudHinted && readCloud && nextFolded.CloudSpace.Available
	needAmbient := len(delta.AddNotes) > 0 && !folded.HasAmbientNote
	rendered := renderDeltaText(delta, folded.CloudSpace, readCloud, needReadCloudHint, needAmbient)
	if needAmbient {
		nextFolded.HasAmbientNote = true
	}
	return ReconcileResult{
		Kind:         ReconcileDelta,
		Entry:        wire.ContextDeltaEntry{ContextDelta: delta, Text: rendered},
		NewSnapshots: newSnaps,
		Folded:       nextFolded,
	}
}

// foldWithNext is the state after the epoch ep, not yet committed, joins
// the timeline at index idx.
func foldWithNext(prev FoldedState, ep wire.ContextEpoch, idx int, rendered string) FoldedState {
	disabled := map[string]bool{}
	for _, name := range ep.DisabledTools {
		disabled[name] = true
	}
	notes := map[string]bool{}
	for _, id := range ep.Notes {
		notes[id] = true
	}
	hist := make(map[string]wire.ToolRef, len(prev.HistoricalTools)+len(ep.Tools))
	for k, v := range prev.HistoricalTools {
		hist[k] = v
	}
	for _, ref := range ep.Tools {
		hist[ref.Name] = ref
	}
	st := FoldedState{
		HasEpoch:         true,
		Notes:            notes,
		HasAmbientNote:   rendered != "" || len(ep.MemoryFragments) > 0,
		EpochIndex:       idx,
		HeaderCutIndex:   idx,
		SegmentID:        ep.SegmentID,
		Layout:           ep.Layout,
		Tools:            slices.Clone(ep.Tools),
		DisabledTools:    disabled,
		Instructions:     ep.Instructions,
		InstructionsHash: ep.InstructionsHash,
		Skills:           slices.Clone(ep.Env.Skills),
		SavedAgents:      slices.Clone(ep.Env.SavedAgents),
		ImageModels:      slices.Clone(ep.Env.ImageModels),
		CloudSpace:       ep.Env.CloudSpace,
		WebMonth:         ep.Env.WebMonth,
		MemorySections:   slices.Clone(ep.Env.MemorySections),
		MemoryReadOnly:   ep.Env.MemoryReadOnly,
		HistoricalTools:  hist,
	}
	st.ReadCloudHinted = epochReadCloudHinted(st)
	return st
}

// carriedNotes reads the epochs and deltas in visible, the entries a new
// epoch is shown with. An epoch's prose must stand on its own for the body
// it is shown with, since earlier epochs and deltas no longer show, so the
// new epoch repeats what they told the model about turns still in it: prev
// comes back with LastSpaceID set to a space one of them recorded other
// than live's, which renders the switch note; schemasUpdated is whether
// one of them was a compat_version epoch.
func carriedNotes(visible []wire.PathEntry, prev, live wire.CloudSpaceState) (wire.CloudSpaceState, bool) {
	schemasUpdated := false
	for _, e := range visible {
		if superseded(e.Entry) {
			continue
		}
		var recorded wire.CloudSpaceState
		if ep, ok := wire.ContextEpochOf(e.Entry); ok {
			schemasUpdated = schemasUpdated || ep.Reason == wire.EpochReasonCompatVersion
			recorded = ep.Env.CloudSpace
		} else if d, ok := wire.ContextDeltaOf(e.Entry); ok && d.CloudSpace != nil {
			recorded = *d.CloudSpace
		} else {
			continue
		}
		if !live.Available || live.SpaceID == "" {
			continue
		}
		for _, id := range []string{recorded.SpaceID, recorded.LastSpaceID} {
			if id != "" && id != live.SpaceID {
				prev.LastSpaceID = id
			}
		}
	}
	return prev, schemasUpdated
}

// visibleToolCallNames returns the sorted, deduplicated tool names called by
// complete, non-superseded assistant nodes in entries.
func visibleToolCallNames(entries []wire.PathEntry) []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range entries {
		n, ok := e.Entry.(wire.Node)
		if !ok || n.Superseded || n.Role != wire.RoleAssistant || n.Incomplete {
			continue
		}
		for _, p := range n.Parts {
			if tc, ok := p.(wire.ToolCall); ok && tc.Name != "" && !seen[tc.Name] {
				seen[tc.Name] = true
				out = append(out, tc.Name)
			}
		}
	}
	slices.Sort(out)
	return out
}
