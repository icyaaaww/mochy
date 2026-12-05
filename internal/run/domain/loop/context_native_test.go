package loop

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// contextHistory is a conversation with three context boundaries: an epoch
// with prose, a delta with prose and an instructions-only delta, whose Text
// is empty. Its timelines store each boundary either as a context entry of
// its own or as the injection node older history holds, at the same refs.
type contextHistory struct {
	snaps map[string]wire.ToolSnapshot
	// steps are the entries in commit order; context[i] is the index in
	// steps of the i-th boundary.
	steps   []wire.Entry
	context []int
}

const (
	boundaryEpoch = iota
	boundaryDelta
	boundaryInstructions
)

func newContextHistory(t *testing.T) contextHistory {
	t.Helper()
	tools := []wire.ToolSnapshot{
		snapOf("Read", "Read files", `{"type":"object"}`, 1),
		snapOf(toolsdomain.ToolActivateSkill, "Activate skill", `{"type":"object"}`, 1),
	}
	h := contextHistory{snaps: map[string]wire.ToolSnapshot{}}
	es := timeline()
	step := func(want ReconcileKind, instructions string, skills ...wire.SkillSummary) {
		t.Helper()
		res := reconcile(ReconcileInput{
			Entries: es, Snapshots: h.snaps, DesiredTools: tools,
			Instructions: instructions, Env: wire.EnvState{Skills: skills},
		})
		if res.Kind != want {
			t.Fatalf("boundary %d = %+v, want kind %d", len(h.context), res, want)
		}
		h.context = append(h.context, len(h.steps))
		h.steps = append(h.steps, res.Entry)
		es = commitReconcile(t, es, h.snaps, res)
	}
	turn := func(nodes ...wire.Node) {
		for _, n := range nodes {
			h.steps = append(h.steps, n)
			es = push(es, n)
		}
	}
	goSkill, sqlSkill := wire.SkillSummary{Name: "go", Description: "Go"}, wire.SkillSummary{Name: "sql", Description: "PG"}
	turn(wUser("u1", "hi"))
	step(ReconcileEpoch, "sys", goSkill)
	turn(wAsst("a1", "ok"), wUser("u2", "more"))
	step(ReconcileDelta, "sys", goSkill, sqlSkill)
	turn(wAsst("a2", "sure"), wUser("u3", "be brief"))
	step(ReconcileDelta, "Be brief.", goSkill, sqlSkill)
	turn(wAsst("a3", "done"))
	if wire.ContextText(h.steps[h.context[boundaryEpoch]]) == "" || wire.ContextText(h.steps[h.context[boundaryDelta]]) == "" {
		t.Fatal("epoch and first delta must carry prose")
	}
	if got := wire.ContextText(h.steps[h.context[boundaryInstructions]]); got != "" {
		t.Fatalf("instructions-only delta Text = %q, want empty", got)
	}
	return h
}

// timeline stores the boundaries marked in legacy as injection nodes and
// the others as context entries of their own.
func (h contextHistory) timeline(t *testing.T, legacy ...int) []wire.PathEntry {
	t.Helper()
	var es []wire.PathEntry
	for i, e := range h.steps {
		if b := slices.Index(h.context, i); b >= 0 && slices.Contains(legacy, b) {
			e = legacyNode(t, kernel.NodeID(fmt.Sprint("ctx", b)), e)
		}
		es = push(es, e)
	}
	return es
}

// A context entry compiles to the same request as the injection node of
// older history holding its text as the one text part, so a branch whose
// history mixes both forms keeps its prefix cache. One with empty Text is
// skipped as an injection with empty Parts is.
func TestContextEntriesCompileAsLegacyInjections(t *testing.T) {
	h := newContextHistory(t)
	all := []int{boundaryEpoch, boundaryDelta, boundaryInstructions}
	variants := map[string][]wire.PathEntry{
		"legacy":                      h.timeline(t, all...),
		"native":                      h.timeline(t),
		"legacy epoch, native deltas": h.timeline(t, boundaryEpoch),
		"native epoch, legacy deltas": h.timeline(t, boundaryDelta, boundaryInstructions),
		"native empty delta only":     h.timeline(t, boundaryEpoch, boundaryDelta),
	}
	want, err := CompileContext(CompileInput{Entries: variants["legacy"], Snapshots: h.snaps})
	if err != nil {
		t.Fatal(err)
	}
	var shown []int
	for _, s := range want.Body {
		shown = append(shown, s.Index)
	}
	if want.Snapshot == nil || want.Snapshot.Index != h.context[boundaryEpoch] || slices.Contains(shown, h.context[boundaryEpoch]) {
		t.Fatalf("snapshot %+v, body %v: want the epoch at %d as the snapshot only", want.Snapshot, shown, h.context[boundaryEpoch])
	}
	if !slices.Contains(shown, h.context[boundaryDelta]) {
		t.Fatalf("body %v does not show the delta after the epoch at %d", shown, h.context[boundaryDelta])
	}
	if slices.Contains(shown, h.context[boundaryInstructions]) {
		t.Fatalf("body %v shows the instructions-only delta at %d", shown, h.context[boundaryInstructions])
	}
	if want.Instructions != "Be brief." || len(want.PrefixHashes) != len(want.Body) {
		t.Fatalf("legacy plan = instructions %q, %d prefix hashes for %d entries", want.Instructions, len(want.PrefixHashes), len(want.Body))
	}
	for name, es := range variants {
		t.Run(name, func(t *testing.T) {
			got, err := CompileContext(CompileInput{Entries: es, Snapshots: h.snaps})
			if err != nil {
				t.Fatal(err)
			}
			if got.ToolsHash != want.ToolsHash || got.HeaderHash != want.HeaderHash || !slices.Equal(got.PrefixHashes, want.PrefixHashes) {
				t.Fatalf("hashes differ from the legacy form: tools %v header %v prefix %v",
					got.ToolsHash == want.ToolsHash, got.HeaderHash == want.HeaderHash, slices.Equal(got.PrefixHashes, want.PrefixHashes))
			}
			if !reflect.DeepEqual(got.Snapshot.Parts(), want.Snapshot.Parts()) {
				t.Fatalf("snapshot parts = %+v, want %+v", got.Snapshot.Parts(), want.Snapshot.Parts())
			}
			if !slices.Equal(got.Body, want.Body) || got.EpochID != want.EpochID || got.Instructions != want.Instructions {
				t.Fatalf("plan = body %v epoch %v instructions %q, want %v %v %q",
					got.Body, got.EpochID, got.Instructions, want.Body, want.EpochID, want.Instructions)
			}
			if chk := CheckPrefixDrift(want.PrefixState(), got.PrefixState()); chk.Drifted || chk.Reason != PrefixStable {
				t.Fatalf("drift against the legacy form = %+v, want stable", chk)
			}
		})
	}

	empty := PlanItemOf(wire.PathEntry{Entry: wire.ContextEpochEntry{}})
	emptyLegacy := PlanItemOf(wire.PathEntry{Entry: wire.Node{Role: wire.RoleInjection, ContextEpoch: &wire.ContextEpoch{}}})
	if !empty.EmptyInjection || empty.HasText || empty.Role != wire.RoleInjection || !reflect.DeepEqual(empty, emptyLegacy) {
		t.Fatalf("empty epoch entry plans as %+v, want %+v", empty, emptyLegacy)
	}
	blank := PlanItemOf(wire.PathEntry{Entry: wire.ContextDeltaEntry{Text: " \n"}})
	if blank.EmptyInjection || blank.HasText {
		t.Fatalf("blank delta entry plans as %+v, want a shown entry without text", blank)
	}
}

// EpochID is the position of the epoch in effect, whichever form stores it;
// the prefix guard sees a new epoch only when that position moves.
func TestEpochIDIsTheEpochRef(t *testing.T) {
	h := newContextHistory(t)
	es := h.timeline(t)
	epochRef := es[h.context[boundaryEpoch]].Ref
	if f := FoldContext(es); f.EpochID != epochRef || f.EpochIndex != h.context[boundaryEpoch] {
		t.Fatalf("folded epoch = %v at %d, want %v at %d", f.EpochID, f.EpochIndex, epochRef, h.context[boundaryEpoch])
	}
	if f := FoldContext(timeline(wUser("u1", "hi"))); f.HasEpoch || f.EpochID != (wire.NodeRef{}) || f.EpochIndex != -1 {
		t.Fatalf("fold without an epoch = %+v, want zero EpochID", f)
	}
	compile := func(es []wire.PathEntry) CompiledPlan {
		t.Helper()
		p, err := CompileContext(CompileInput{Entries: es, Snapshots: h.snaps})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	prev := compile(es)
	legacy := compile(h.timeline(t, boundaryEpoch))
	if prev.EpochID != epochRef || legacy.EpochID != epochRef || prev.PrefixState().EpochID != epochRef {
		t.Fatalf("compiled epoch = %v (legacy %v), want %v", prev.EpochID, legacy.EpochID, epochRef)
	}

	es = push(es, wUser("u4", "go on"))
	next := compile(es)
	if chk := CheckPrefixDrift(prev.PrefixState(), next.PrefixState()); chk.Drifted || !chk.Allowed || chk.Reason != PrefixStable {
		t.Fatalf("same epoch, one more turn: drift = %+v, want stable", chk)
	}

	in := ReconcileInput{
		Entries: es, Snapshots: h.snaps, Instructions: "Be brief.",
		DesiredTools: []wire.ToolSnapshot{
			snapOf("Read", "Read files", `{"type":"object"}`, 1),
			snapOf(toolsdomain.ToolActivateSkill, "Activate skill", `{"type":"object"}`, 1),
		},
		Env:    wire.EnvState{Skills: []wire.SkillSummary{{Name: "go", Description: "Go"}, {Name: "sql", Description: "PG"}}},
		Policy: func(RebakeInput) (string, bool) { return "idle_ttl", true },
	}
	rebake := reconcile(in)
	if rebake.Kind != ReconcileEpoch || rebake.Reason != "idle_ttl" {
		t.Fatalf("policy rebake = %+v", rebake)
	}
	if rebake.Folded.EpochID != (wire.NodeRef{}) || rebake.Folded.EpochIndex != len(es) {
		t.Fatalf("uncommitted epoch folds as %v at %d, want zero ref at %d", rebake.Folded.EpochID, rebake.Folded.EpochIndex, len(es))
	}
	es = commitReconcile(t, es, h.snaps, rebake)
	rebaked := compile(es)
	if rebaked.EpochID != lastRef(es) {
		t.Fatalf("rebaked epoch = %v, want %v", rebaked.EpochID, lastRef(es))
	}
	if chk := CheckPrefixDrift(next.PrefixState(), rebaked.PrefixState()); !chk.Allowed || chk.Reason != PrefixAllowedNewEpoch {
		t.Fatalf("new epoch drift = %+v, want %q", chk, PrefixAllowedNewEpoch)
	}
}

// A compaction segment can end at a context entry: the plan hides the path
// through it, and the reconciler sees the segment in effect.
func TestSegmentEndingAtContextEntry(t *testing.T) {
	h := newContextHistory(t)
	at := h.context[boundaryDelta]
	for name, es := range map[string][]wire.PathEntry{
		"native": h.timeline(t),
		"legacy": h.timeline(t, boundaryEpoch, boundaryDelta, boundaryInstructions),
	} {
		t.Run(name, func(t *testing.T) {
			seg := &convdomain.SegmentView{ID: "b:40", UpTo: es[at].Ref, Summary: "earlier"}
			items := make([]PlanItem, len(es))
			for i, e := range es {
				items[i] = PlanItemOf(e)
			}
			if items[at].Ref != seg.UpTo || items[at].Role != wire.RoleInjection {
				t.Fatalf("segment end plans as %+v", items[at])
			}
			if got := SegmentAt(items, seg); got != at {
				t.Fatalf("SegmentAt = %d, want %d", got, at)
			}
			p := BuildPlan(items, seg)
			if p.Segment != seg || len(p.Visible) == 0 || p.Visible[0] != at+1 {
				t.Fatalf("BuildPlan = %+v, want the segment then the path after %d", p, at)
			}
			if active, idx := activeSegmentOf(es, seg); active != seg || idx != at {
				t.Fatalf("activeSegmentOf = (%v, %d), want (%v, %d)", active, idx, seg, at)
			}
			plan, err := CompileContext(CompileInput{Entries: es, Segment: seg, Snapshots: h.snaps})
			if err != nil {
				t.Fatal(err)
			}
			if plan.Segment != seg || len(plan.Body) == 0 || plan.Body[0].Index <= at || len(plan.PrefixHashes) != len(plan.Body)+1 {
				t.Fatalf("compiled = segment %v body %v (%d hashes), want everything after %d behind the summary", plan.Segment, plan.Body, len(plan.PrefixHashes), at)
			}
			in := ReconcileInput{Entries: es, Segment: seg, Snapshots: h.snaps, Instructions: "Be brief."}
			if reason, ok := NeedsEpoch(FoldContext(es), in); !ok || reason != wire.EpochReasonCompaction {
				t.Fatalf("NeedsEpoch = (%q, %v), want compaction", reason, ok)
			}
			if ep := epochOf(t, reconcile(in)); ep.SegmentID != seg.ID {
				t.Fatalf("compaction epoch bound to %q, want %q", ep.SegmentID, seg.ID)
			}

			off := &convdomain.SegmentView{ID: "b:41", UpTo: wire.NodeRef{Branch: testBranch, Seq: 999}}
			if SegmentAt(items, off) != -1 || BuildPlan(items, off).Segment != nil {
				t.Fatal("a segment ending off the path must be ignored")
			}
			if active, idx := activeSegmentOf(es, off); active != nil || idx != -1 {
				t.Fatalf("activeSegmentOf(off path) = (%v, %d)", active, idx)
			}
		})
	}
}

// Live values are cleaned of NUL the way storing cleans an entry, before
// skill descriptions are truncated, so a NUL in a skill description, a
// preset or the instructions is no change at the next boundary, whatever
// side of the truncation budget it falls on.
func TestSanitizedLiveStateMatchesStoredBoundary(t *testing.T) {
	maxBytes := MaxSkillDescTokens * toolsdomain.BytesPerToken
	skills := []wire.SkillSummary{
		{Name: "short", Description: "run\x00it"},
		{Name: "head", Description: "\x00" + strings.Repeat("a", maxBytes+10)},
		{Name: "cut", Description: strings.Repeat("b", maxBytes-4) + "\x00" + strings.Repeat("b", 10)},
		{Name: "tail", Description: strings.Repeat("c", maxBytes+10) + "\x00"},
	}
	presets := []wire.PresetSummary{{ID: "p1", Name: "Bot\x00", Description: "helps\x00"}}
	tools := []wire.ToolSnapshot{
		snapOf(toolsdomain.ToolActivateSkill, "Activate skill", `{"type":"object"}`, 1),
		snapOf(ToolAgent, "Delegate", `{"type":"object"}`, 1),
	}
	live := func(es []wire.PathEntry, snaps map[string]wire.ToolSnapshot, instructions string, env wire.EnvState) ReconcileInput {
		return ReconcileInput{Entries: es, Snapshots: snaps, DesiredTools: tools, Instructions: instructions, Env: env}
	}
	nul := wire.EnvState{Skills: skills, SavedAgents: presets}
	// store commits r as storing does and checks the same live state is
	// then no change (and that a Policy callback sees sanitized inputs).
	store := func(t *testing.T, es []wire.PathEntry, snaps map[string]wire.ToolSnapshot, r ReconcileResult) []wire.PathEntry {
		t.Helper()
		es = commitStored(t, es, snaps, r)
		var policySaw RebakeInput
		in := live(es, snaps, "sys\x00prompt", nul)
		in.Policy = func(ri RebakeInput) (string, bool) {
			policySaw = ri
			return "", false
		}
		next := reconcile(in)
		if next.Kind != ReconcileNoop {
			t.Fatalf("after the stored boundary = %+v, want ReconcileNoop", next)
		}
		if strings.ContainsRune(policySaw.Instructions, 0) ||
			strings.ContainsRune(policySaw.Env.Skills[0].Description, 0) ||
			strings.ContainsRune(policySaw.Env.SavedAgents[0].Name, 0) {
			t.Fatalf("policy saw unsanitized NUL: %+v", policySaw)
		}
		return es
	}

	t.Run("epoch", func(t *testing.T) {
		snaps := map[string]wire.ToolSnapshot{}
		es := timeline(wUser("u1", "hi"))
		r := reconcile(live(es, snaps, "sys\x00prompt", nul))
		if r.Kind != ReconcileEpoch {
			t.Fatalf("first boundary = %+v, want an epoch", r)
		}
		store(t, es, snaps, r)
	})
	t.Run("delta", func(t *testing.T) {
		snaps := map[string]wire.ToolSnapshot{}
		es := timeline(wUser("u1", "hi"))
		es = commitStored(t, es, snaps, reconcile(live(es, snaps, "sys", wire.EnvState{})))
		es = push(es, wAsst("a1", "ok"), wUser("u2", "more"))
		r := reconcile(live(es, snaps, "sys\x00prompt", nul))
		d := deltaOf(t, r)
		if d.SetInstructions == nil || len(d.SkillsAdded) != len(skills) || len(d.AgentsAdded) != len(presets) {
			t.Fatalf("delta = %+v, want instructions, skills and presets", d)
		}
		store(t, es, snaps, r)
	})
}

// commitStored commits r's entry as storing writes it, NUL replaced.
func commitStored(t *testing.T, es []wire.PathEntry, snaps map[string]wire.ToolSnapshot, r ReconcileResult) []wire.PathEntry {
	t.Helper()
	addSnaps(snaps, r.NewSnapshots...)
	return push(es, wire.SanitizedEntry(r.Entry))
}

// A context entry may not follow an open call, in either form; a tool
// result still may, and once the calls are answered a context entry
// changes nothing the attempt reads.
func TestAttemptViewContextEntries(t *testing.T) {
	native := []wire.Entry{wire.ContextEpochEntry{Text: "reminder"}, wire.ContextDeltaEntry{}, wire.ContextDeltaEntry{Text: "delta"}}
	legacy := wire.Node{ID: "i", Role: wire.RoleInjection, ContextDelta: &wire.ContextDelta{}}
	open := []wire.Entry{user("u"), asst("a", "r", "x")}
	for _, e := range append(slices.Clone(native), legacy) {
		if _, err := Fold("r", append(slices.Clone(open), e)); !errors.Is(err, ErrMalformedHistory) {
			t.Fatalf("%T after an open call: err = %v, want ErrMalformedHistory", e, err)
		}
	}

	answered := append(slices.Clone(open), result("t", "x"))
	want, err := Fold("r", answered)
	if err != nil || len(want.Open) != 0 || want.LastNode != "t" {
		t.Fatalf("tool result after an open call = %+v, %v", want, err)
	}
	stray := result("t", "x")
	stray.ContextDelta = &wire.ContextDelta{}
	if v, err := Fold("r", append(slices.Clone(open), stray)); err != nil || !reflect.DeepEqual(v, want) {
		t.Fatalf("tool result holding a delta = %+v, %v, want %+v", v, err, want)
	}
	if got, err := Fold("r", append(slices.Clone(answered), native...)); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("context entries after the results = %+v, %v, want %+v", got, err, want)
	}

	cut := asst("a", "r")
	cut.Incomplete = true
	base := []wire.Entry{user("u"), cut}
	v, err := Fold("r", append(slices.Clone(base), native...))
	if err != nil || v.CutRun != "r" || v.LastNode != "a" || v.Committed != 1 {
		t.Fatalf("context entries after a cut reply = %+v, %v, want it still cut", v, err)
	}
	if v, err := Fold("r", append([]wire.Entry{user("u")}, native...)); err != nil || !v.First() || v.LastNode != "u" {
		t.Fatalf("context entries before the run's first node = %+v, %v, want First", v, err)
	}
}
