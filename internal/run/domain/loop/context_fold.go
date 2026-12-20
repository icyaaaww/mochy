package loop

import (
	"cmp"
	"maps"
	"slices"

	"github.com/mochyai/mochy/internal/msg/wire"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// FoldedState is the structured context state folded from the latest active
// ContextEpoch and all subsequent non-superseded ContextDelta entries on a
// branch path. EpochID is the epoch's position, zero before it commits;
// EpochIndex its index on the timeline folded; HeaderCutIndex is the latest
// timeline index where the request header changed (EpochIndex, or a later
// delta carrying AddTools or SetInstructions); Layout the request layout
// it was opened for.
type FoldedState struct {
	HasEpoch         bool
	Notes            map[string]bool
	HasAmbientNote   bool
	EpochID          wire.NodeRef
	EpochIndex       int
	HeaderCutIndex   int
	SegmentID        string
	Layout           int
	Tools            []wire.ToolRef
	DisabledTools    map[string]bool
	Instructions     string
	InstructionsHash string
	// EpochModelInstructions is the active epoch's frozen header model
	// instructions (never mutated by mid-epoch deltas); ModelInstructions is
	// the effective value after applying subsequent SetModelInstructions deltas.
	EpochModelInstructions string
	ModelInstructions      string
	Skills                 []wire.SkillSummary
	SavedAgents            []wire.PresetSummary
	ImageModels            []wire.ImageModelSummary
	CloudSpace             wire.CloudSpaceState
	ExecEnv                *wire.ExecEnvState
	ReadCloudHinted        bool
	WebMonth               string
	// EpochHasMemory reports whether the active epoch carries non-empty
	// MemoryFragments. Memory holds the normalized MemoryScope the epoch was
	// opened for (zero when disabled).
	EpochHasMemory bool
	Memory         MemoryScope
	// HistoricalTools maps tool name -> most recent ToolRef seen in any
	// non-superseded ContextEpoch or ContextDelta along the entire path.
	// Compaction and fork_uncompacted Re-bake consult it first so visible
	// historical tool_use calls keep their original CAS declaration even
	// when the tool is not registered in the current deployment.
	HistoricalTools map[string]wire.ToolRef
}

// HasTool reports whether name is declared in the active epoch's tool list
// (whether currently enabled or disabled under scheme A).
func (f FoldedState) HasTool(name string) bool {
	_, ok := f.ToolRef(name)
	return ok
}

// ToolRef returns the active epoch's ToolRef for name, if declared.
func (f FoldedState) ToolRef(name string) (wire.ToolRef, bool) {
	for _, ref := range f.Tools {
		if ref.Name == name {
			return ref, true
		}
	}
	return wire.ToolRef{}, false
}

// ActiveTools returns the declared tools that are not currently disabled.
func (f FoldedState) ActiveTools() []wire.ToolRef {
	var out []wire.ToolRef
	for _, ref := range f.Tools {
		if !f.DisabledTools[ref.Name] {
			out = append(out, ref)
		}
	}
	return out
}

// FoldContext folds the active ContextEpoch and all subsequent ContextDelta
// entries on the timeline, while also collecting the most recent ToolRef per
// tool name across every non-superseded Epoch and Delta on the full path.
func FoldContext(entries []wire.PathEntry) FoldedState {
	hist := map[string]wire.ToolRef{}
	epochIdx := -1
	var ep wire.ContextEpoch
	for i, e := range entries {
		if superseded(e.Entry) {
			continue
		}
		if x, ok := wire.ContextEpochOf(e.Entry); ok {
			for _, ref := range x.Tools {
				hist[ref.Name] = ref
			}
			epochIdx, ep = i, x
		}
		if d, ok := wire.ContextDeltaOf(e.Entry); ok {
			for _, ref := range d.AddTools {
				hist[ref.Name] = ref
			}
		}
	}
	if epochIdx < 0 {
		return FoldedState{
			EpochIndex:      -1,
			HeaderCutIndex:  -1,
			Notes:           map[string]bool{},
			DisabledTools:   map[string]bool{},
			HistoricalTools: hist,
		}
	}
	instrHash, _ := wire.EntryInstructionsHash(entries[epochIdx].Entry)
	epText, _ := entryFrozenText(entries[epochIdx].Entry)
	st := foldEpochState(ep, entries[epochIdx].Ref, epochIdx, epText, instrHash, hist)
	for off, e := range entries[epochIdx+1:] {
		if superseded(e.Entry) {
			continue
		}
		if d, ok := wire.ContextDeltaOf(e.Entry); ok {
			idx := epochIdx + 1 + off
			if len(d.AddTools) > 0 || d.SetInstructions != nil {
				st.HeaderCutIndex = idx
			}
			applyContextDelta(&st, d)
			dText, _ := entryFrozenText(e.Entry)
			if len(d.AddNotes) == 0 && hasLegacyUntrustedNote(dText) {
				st.Notes[wire.ContextNoteUntrustedData] = true
			}
			if _, ok := unwrapEpochShell(dText); ok {
				st.HasAmbientNote = true
			}
		}
	}
	return st
}

// foldEpochState initializes a FoldedState from a single ContextEpoch entry.
// Both FoldContext (committed history) and foldWithNext (just-planned epoch)
// call this single source of truth so live and re-folded states never diverge.
func foldEpochState(ep wire.ContextEpoch, ref wire.NodeRef, idx int, epText, instrHash string, hist map[string]wire.ToolRef) FoldedState {
	disabled := map[string]bool{}
	for _, name := range ep.DisabledTools {
		disabled[name] = true
	}
	notes := map[string]bool{}
	if len(ep.Notes) > 0 {
		for _, id := range ep.Notes {
			notes[id] = true
		}
	} else if hasLegacyUntrustedNote(epText) {
		notes[wire.ContextNoteUntrustedData] = true
	}
	hasMemory := wire.EpochHasMemory(ep)
	headerCut := idx
	if ep.Reason == wire.EpochReasonLegacyBaseline &&
		epText == "" && !hasMemory && len(ep.Tools) == 0 && ep.Instructions == "" && ep.ModelInstructions == "" {
		headerCut = -1
	}
	st := FoldedState{
		HasEpoch:               true,
		Notes:                  notes,
		HasAmbientNote:         epText != "" || hasMemory,
		EpochID:                ref,
		EpochIndex:             idx,
		HeaderCutIndex:         headerCut,
		SegmentID:              ep.SegmentID,
		Layout:                 ep.Layout,
		Tools:                  slices.Clone(ep.Tools),
		DisabledTools:          disabled,
		Instructions:           ep.Instructions,
		InstructionsHash:       instrHash,
		EpochModelInstructions: ep.ModelInstructions,
		ModelInstructions:      ep.ModelInstructions,
		Skills:                 normalizeSkills(ep.Env.Skills),
		SavedAgents:            normalizePresets(ep.Env.SavedAgents),
		ImageModels:            normalizeImageModels(ep.Env.ImageModels),
		CloudSpace:             normalizeCloudSpace(ep.Env.CloudSpace),
		ExecEnv:                normalizeExecEnv(ep.Env.ExecEnv),
		WebMonth:               ep.Env.WebMonth,
		EpochHasMemory:         hasMemory,
		Memory:                 EpochMemoryScope(ep),
		HistoricalTools:        hist,
	}
	st.ReadCloudHinted = epochReadCloudHinted(st)
	return st
}

// superseded reports whether e is a node kept for display only.
func superseded(e wire.Entry) bool {
	n, ok := e.(wire.Node)
	return ok && n.Superseded
}

func applyContextDelta(st *FoldedState, d wire.ContextDelta) {
	for _, ref := range d.AddTools {
		if !st.HasTool(ref.Name) {
			st.Tools = append(st.Tools, ref)
		}
		delete(st.DisabledTools, ref.Name)
		st.HistoricalTools[ref.Name] = ref
	}
	for _, name := range d.DisableTools {
		st.DisabledTools[name] = true
	}
	for _, name := range d.EnableTools {
		delete(st.DisabledTools, name)
	}
	if d.SetInstructions != nil {
		st.Instructions = *d.SetInstructions
		if d.InstructionsHash != "" {
			st.InstructionsHash = d.InstructionsHash
		} else {
			st.InstructionsHash = wire.InstructionsHash(st.Instructions)
		}
	}
	if d.SetModelInstructions != nil {
		st.ModelInstructions = *d.SetModelInstructions
	}
	if len(d.SkillsAdded) > 0 || len(d.SkillsUpdated) > 0 || len(d.SkillsRemoved) > 0 {
		byName := map[string]wire.SkillSummary{}
		for _, s := range st.Skills {
			byName[s.Name] = s
		}
		for _, name := range d.SkillsRemoved {
			delete(byName, name)
		}
		for _, s := range d.SkillsUpdated {
			s.Description = truncateTokensHead(s.Description, MaxSkillDescTokens)
			byName[s.Name] = s
		}
		for _, s := range d.SkillsAdded {
			s.Description = truncateTokensHead(s.Description, MaxSkillDescTokens)
			byName[s.Name] = s
		}
		st.Skills = sortedSkills(byName)
	}
	if len(d.AgentsAdded) > 0 || len(d.AgentsUpdated) > 0 || len(d.AgentsRemoved) > 0 {
		byID := map[string]wire.PresetSummary{}
		for _, a := range st.SavedAgents {
			byID[a.ID] = a
		}
		for _, id := range d.AgentsRemoved {
			delete(byID, id)
		}
		for _, a := range d.AgentsUpdated {
			byID[a.ID] = a
		}
		for _, a := range d.AgentsAdded {
			byID[a.ID] = a
		}
		st.SavedAgents = sortedPresets(byID)
	}
	if len(d.ImageModelsAdded) > 0 || len(d.ImageModelsUpdated) > 0 || len(d.ImageModelsRemoved) > 0 {
		byID := map[string]wire.ImageModelSummary{}
		for _, m := range st.ImageModels {
			byID[m.ID] = m
		}
		for _, id := range d.ImageModelsRemoved {
			delete(byID, id)
		}
		for _, m := range d.ImageModelsUpdated {
			byID[m.ID] = m
		}
		for _, m := range d.ImageModelsAdded {
			byID[m.ID] = m
		}
		st.ImageModels = sortedImageModels(byID)
	}
	if d.CloudSpace != nil {
		cs := *d.CloudSpace
		if cs.SpaceID != "" && cs.LastSpaceID == "" {
			cs.LastSpaceID = cs.SpaceID
		}
		if cs.LastSpaceID == "" {
			cs.LastSpaceID = st.CloudSpace.LastSpaceID
		}
		st.CloudSpace = cs
	}
	if d.ExecEnv != nil {
		st.ExecEnv = normalizeExecEnv(d.ExecEnv)
	}
	switch {
	case !st.CloudSpace.Available, st.CloudSpace.ReadCloudOff:
		st.ReadCloudHinted = false
	case st.HasTool(toolsdomain.ToolRead) && !st.DisabledTools[toolsdomain.ToolRead]:
		st.ReadCloudHinted = true
	}
	if d.WebMonth != "" {
		st.WebMonth = d.WebMonth
	}
	for _, id := range d.AddNotes {
		if st.Notes == nil {
			st.Notes = map[string]bool{}
		}
		st.Notes[id] = true
	}
}

// epochReadCloudHinted is whether an epoch told the model that Read reads
// space:/: the space was available and Read was active and reached it. The
// hint stays told across a Delta that disables Read, since the text is
// still in the context; it is lost when the space or Read's reach to it is.
func epochReadCloudHinted(st FoldedState) bool {
	return st.CloudSpace.Available && !st.CloudSpace.ReadCloudOff &&
		st.HasTool(toolsdomain.ToolRead) && !st.DisabledTools[toolsdomain.ToolRead]
}

func cloneFolded(f FoldedState) FoldedState {
	out := f
	out.Notes = maps.Clone(f.Notes)
	if out.Notes == nil {
		out.Notes = map[string]bool{}
	}
	out.Tools = slices.Clone(f.Tools)
	out.DisabledTools = maps.Clone(f.DisabledTools)
	if out.DisabledTools == nil {
		out.DisabledTools = map[string]bool{}
	}
	out.Skills = slices.Clone(f.Skills)
	out.SavedAgents = slices.Clone(f.SavedAgents)
	out.ImageModels = slices.Clone(f.ImageModels)
	out.ExecEnv = f.ExecEnv.Clone()
	out.Memory.Sections = slices.Clone(f.Memory.Sections)
	out.HistoricalTools = maps.Clone(f.HistoricalTools)
	if out.HistoricalTools == nil {
		out.HistoricalTools = map[string]wire.ToolRef{}
	}
	return out
}

func normalizeSkills(in []wire.SkillSummary) []wire.SkillSummary {
	if len(in) == 0 {
		return nil
	}
	byName := make(map[string]wire.SkillSummary, len(in))
	for _, s := range in {
		s.Description = truncateTokensHead(s.Description, MaxSkillDescTokens)
		byName[s.Name] = s
	}
	return sortedSkills(byName)
}

func sortedSkills(byName map[string]wire.SkillSummary) []wire.SkillSummary {
	if len(byName) == 0 {
		return nil
	}
	out := make([]wire.SkillSummary, 0, len(byName))
	for _, s := range byName {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b wire.SkillSummary) int {
		return cmp.Compare(a.Name, b.Name)
	})
	return out
}

func normalizePresets(in []wire.PresetSummary) []wire.PresetSummary {
	if len(in) == 0 {
		return nil
	}
	byID := make(map[string]wire.PresetSummary, len(in))
	for _, p := range in {
		byID[p.ID] = p
	}
	return sortedPresets(byID)
}

func sortedPresets(byID map[string]wire.PresetSummary) []wire.PresetSummary {
	if len(byID) == 0 {
		return nil
	}
	out := make([]wire.PresetSummary, 0, len(byID))
	for _, p := range byID {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b wire.PresetSummary) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func normalizeImageModels(in []wire.ImageModelSummary) []wire.ImageModelSummary {
	if len(in) == 0 {
		return nil
	}
	byID := make(map[string]wire.ImageModelSummary, len(in))
	for _, m := range in {
		byID[m.ID] = m
	}
	return sortedImageModels(byID)
}

func sortedImageModels(byID map[string]wire.ImageModelSummary) []wire.ImageModelSummary {
	if len(byID) == 0 {
		return nil
	}
	out := make([]wire.ImageModelSummary, 0, len(byID))
	for _, m := range byID {
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b wire.ImageModelSummary) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func normalizeCloudSpace(cs wire.CloudSpaceState) wire.CloudSpaceState {
	if cs.Available && cs.SpaceID != "" && cs.LastSpaceID == "" {
		cs.LastSpaceID = cs.SpaceID
	}
	if !cs.Available {
		cs.SpaceID = ""
	}
	return cs
}

func normalizeExecEnv(ee *wire.ExecEnvState) *wire.ExecEnvState {
	if ee == nil {
		return nil
	}
	out := *ee
	out.Mounted = nil
	if len(ee.Mounted) > 0 {
		type key struct{ kind, id string }
		seen := make(map[key]wire.MountedEnv, len(ee.Mounted))
		for _, m := range ee.Mounted {
			if m.ID == "" {
				continue
			}
			seen[key{m.Kind, m.ID}] = m
		}
		if len(seen) > 0 {
			out.Mounted = make([]wire.MountedEnv, 0, len(seen))
			for _, m := range seen {
				out.Mounted = append(out.Mounted, m)
			}
			slices.SortFunc(out.Mounted, func(a, b wire.MountedEnv) int {
				return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID))
			})
		}
	}
	return &out
}

// nextCloudSpace is the space state to record from live; readOff is
// whether this run's Read cannot reach the space.
func nextCloudSpace(live, prev wire.CloudSpaceState, readOff bool) wire.CloudSpaceState {
	if live.Available {
		last := live.SpaceID
		if last == "" {
			last = prev.LastSpaceID
		}
		return wire.CloudSpaceState{
			Available:    true,
			SpaceID:      live.SpaceID,
			LastSpaceID:  last,
			HostScope:    live.HostScope,
			ReadCloudOff: readOff,
		}
	}
	return wire.CloudSpaceState{
		Available:   false,
		SpaceID:     "",
		LastSpaceID: prev.LastSpaceID,
		HostScope:   live.HostScope,
	}
}

func diffSkills(oldList, newList []wire.SkillSummary) (added, updated []wire.SkillSummary, removed []string) {
	oldByName := make(map[string]wire.SkillSummary, len(oldList))
	for _, s := range oldList {
		oldByName[s.Name] = s
	}
	newByName := make(map[string]wire.SkillSummary, len(newList))
	for _, s := range newList {
		newByName[s.Name] = s
		prev, ok := oldByName[s.Name]
		if !ok {
			added = append(added, s)
		} else if prev.Description != s.Description {
			updated = append(updated, s)
		}
	}
	for _, s := range oldList {
		if _, ok := newByName[s.Name]; !ok {
			removed = append(removed, s.Name)
		}
	}
	return added, updated, removed
}

func diffPresets(oldList, newList []wire.PresetSummary) (added, updated []wire.PresetSummary, removed []string) {
	oldByID := make(map[string]wire.PresetSummary, len(oldList))
	for _, a := range oldList {
		oldByID[a.ID] = a
	}
	newByID := make(map[string]wire.PresetSummary, len(newList))
	for _, a := range newList {
		newByID[a.ID] = a
		prev, ok := oldByID[a.ID]
		if !ok {
			added = append(added, a)
		} else if prev.Name != a.Name || prev.Description != a.Description {
			updated = append(updated, a)
		}
	}
	for _, a := range oldList {
		if _, ok := newByID[a.ID]; !ok {
			removed = append(removed, a.ID)
		}
	}
	return added, updated, removed
}

func diffImageModels(oldList, newList []wire.ImageModelSummary) (added, updated []wire.ImageModelSummary, removed []string) {
	oldByID := make(map[string]wire.ImageModelSummary, len(oldList))
	for _, m := range oldList {
		oldByID[m.ID] = m
	}
	newByID := make(map[string]wire.ImageModelSummary, len(newList))
	for _, m := range newList {
		newByID[m.ID] = m
		prev, ok := oldByID[m.ID]
		if !ok {
			added = append(added, m)
		} else if prev.Name != m.Name || prev.Description != m.Description {
			updated = append(updated, m)
		}
	}
	for _, m := range oldList {
		if _, ok := newByID[m.ID]; !ok {
			removed = append(removed, m.ID)
		}
	}
	return added, updated, removed
}

func isDeltaEmpty(d wire.ContextDelta) bool {
	return len(d.AddTools) == 0 &&
		len(d.DisableTools) == 0 &&
		len(d.EnableTools) == 0 &&
		d.SetInstructions == nil &&
		d.SetModelInstructions == nil &&
		len(d.SkillsAdded) == 0 &&
		len(d.SkillsUpdated) == 0 &&
		len(d.SkillsRemoved) == 0 &&
		len(d.AgentsAdded) == 0 &&
		len(d.AgentsUpdated) == 0 &&
		len(d.AgentsRemoved) == 0 &&
		len(d.ImageModelsAdded) == 0 &&
		len(d.ImageModelsUpdated) == 0 &&
		len(d.ImageModelsRemoved) == 0 &&
		d.CloudSpace == nil &&
		d.ExecEnv == nil &&
		d.WebMonth == "" &&
		len(d.AddNotes) == 0
}
