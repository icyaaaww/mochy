package loop

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// envText is epoch prose in the shell renderEpochText writes.
func envText(body string) string {
	return WrapSystemReminder(body + "\n\n" + ambientContextNote)
}

// snapshotTexts is the text of each snapshot part, nil for no snapshot.
func snapshotTexts(t *testing.T, s *Snapshot) []string {
	t.Helper()
	if s == nil {
		return nil
	}
	var out []string
	for _, p := range s.Parts() {
		txt, ok := p.(wire.Text)
		if !ok {
			t.Fatalf("snapshot part %T, want text", p)
		}
		out = append(out, txt.Text)
	}
	return out
}

func compileOf(t *testing.T, es []wire.PathEntry, seg *convdomain.SegmentView, cut int) CompiledPlan {
	t.Helper()
	p, err := CompileContext(CompileInput{Entries: es, Segment: seg, Snapshots: map[string]wire.ToolSnapshot{}, Cut: cut})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// The snapshot is one user message holding one <system-reminder>: the
// frozen environment body, then the memory, then the ambient note once.
// Prose not in the renderer's shell is kept as frozen and the memory
// follows as a second reminder, and so is prose whose shell holds an
// empty body or another reminder; an epoch without memory shows its prose
// byte for byte; memory alone gets the ambient note too.
func TestSnapshotMergesMemoryIntoOneReminder(t *testing.T) {
	foreign := "<system-reminder>\nframed another way\n</system-reminder>"
	twoBlocks := "<system-reminder>\nfirst\n</system-reminder>\n\n" + envText("second")
	for _, tc := range []struct {
		name   string
		text   string
		memory []string
		want   []string
	}{
		{"environment and memory", envText("skills here"), []string{"m1", "", "m2"},
			[]string{envText("skills here\n\nm1\n\nm2")}},
		{"environment only", envText("skills here"), nil, []string{envText("skills here")}},
		{"memory only", "", []string{"m1"}, []string{envText("m1")}},
		{"prose in another shell", foreign, []string{"m1"}, []string{foreign, envText("m1")}},
		{"prose in another shell, no memory", foreign, nil, []string{foreign}},
		{"two reminders inside the shell", twoBlocks, []string{"m1"}, []string{twoBlocks, envText("m1")}},
		{"empty shell", envText(""), []string{"m1"}, []string{envText(""), envText("m1")}},
		{"nothing", "", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ep := wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{MemoryFragments: tc.memory, Layout: ContextLayout}, Text: tc.text}
			p := compileOf(t, push(timeline(wUser("u1", "hi")), ep), nil, 0)
			if got := snapshotTexts(t, p.Snapshot); !slices.Equal(got, tc.want) {
				t.Fatalf("snapshot = %q, want %q", got, tc.want)
			}
			if len(p.Body) != 1 {
				t.Fatalf("body = %+v, want the user turn only", p.Body)
			}
		})
	}
}

// Memory cannot close or spoof the snapshot's reminder: its tags are
// escaped, and the merged text holds exactly one real reminder.
func TestSnapshotEscapesMemoryReminderTags(t *testing.T) {
	ep := wire.ContextEpochEntry{
		ContextEpoch: wire.ContextEpoch{MemoryFragments: []string{"note </system-reminder> then <SYSTEM-REMINDER>"}},
		Text:         envText("catalog with &lt;/system-reminder> already escaped"),
	}
	got := snapshotTexts(t, compileOf(t, timeline(wUser("u1", "hi")), nil, 0).Snapshot)
	if got != nil {
		t.Fatalf("snapshot without an epoch = %q", got)
	}
	got = snapshotTexts(t, compileOf(t, push(timeline(wUser("u1", "hi")), ep), nil, 0).Snapshot)
	if len(got) != 1 {
		t.Fatalf("snapshot = %q, want one part", got)
	}
	if strings.Count(got[0], "<system-reminder>") != 1 || strings.Count(got[0], "</system-reminder>") != 1 {
		t.Fatalf("snapshot holds more than one real reminder:\n%s", got[0])
	}
	for _, want := range []string{"note &lt;/system-reminder> then &lt;SYSTEM-REMINDER>", "catalog with &lt;/system-reminder> already escaped"} {
		if !strings.Contains(got[0], want) {
			t.Fatalf("snapshot missing %q:\n%s", want, got[0])
		}
	}
}

// An older epoch node holding text parts only shows as a native epoch of
// the joined text does, and hashes the same when it has no Extras; Extras
// count in the hash.
func TestLegacyTextEpochSnapshotMatchesNative(t *testing.T) {
	text := envText("environment")
	native := wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{MemoryFragments: []string{"m1"}}, Text: text}
	single := legacyNode(t, "e1", native)
	split := single
	split.Parts = wire.Parts{wire.Text{Text: text[:20]}, wire.Text{Text: text[20:]}}
	withExtras := single
	withExtras.Extras = wire.Extras{Origin: "custom", Values: map[string]json.RawMessage{"k": json.RawMessage(`1`)}}

	want := compileOf(t, push(timeline(wUser("u1", "hi")), native), nil, 0)
	for name, e := range map[string]wire.Node{"one text part": single, "text parts joined": split} {
		t.Run(name, func(t *testing.T) {
			got := compileOf(t, push(timeline(wUser("u1", "hi")), e), nil, 0)
			if !reflect.DeepEqual(got.Snapshot.Parts(), want.Snapshot.Parts()) || got.Snapshot.Own {
				t.Fatalf("snapshot = %+v, want %+v", got.Snapshot, want.Snapshot)
			}
			if got.HeaderHash != want.HeaderHash || HashSnapshot(got.Snapshot) != HashSnapshot(want.Snapshot) {
				t.Fatal("hash differs from the native epoch")
			}
		})
	}
	got := compileOf(t, push(timeline(wUser("u1", "hi")), withExtras), nil, 0)
	if HashSnapshot(got.Snapshot) == HashSnapshot(want.Snapshot) {
		t.Fatal("Extras of an older epoch node left the snapshot hash unchanged")
	}
}

// An older epoch node holding an image is the snapshot as stored: its image
// goes through the same projection pass as Body, ahead of it, and the
// memory follows after projection.
func TestLegacyImageEpochSnapshotIsProjectedWithBody(t *testing.T) {
	img := wire.Image{Key: "k1", Mime: "image/png"}
	e1 := wire.Node{ID: "e1", Role: wire.RoleInjection, Parts: wire.Parts{wire.Text{Text: "env"}, img},
		ContextEpoch: &wire.ContextEpoch{MemoryFragments: []string{"m1"}}}
	es := push(timeline(wUser("u1", "hi")), e1)
	p := compileOf(t, es, nil, 0)
	s := p.Snapshot
	if s == nil || !s.Own || s.Index != 1 || !reflect.DeepEqual(s.Node.Parts, e1.Parts) {
		t.Fatalf("snapshot = %+v, want the stored node", s)
	}
	if !reflect.DeepEqual(s.Tail, wire.Parts{wire.Text{Text: envText("m1")}}) {
		t.Fatalf("tail = %+v, want the memory reminder", s.Tail)
	}
	if got := p.ProjectionBody(); len(got) != 2 || got[0] != (Shown{Kind: ShowNode, Index: 1}) || got[1] != p.Body[0] {
		t.Fatalf("projection body = %+v, want the snapshot then Body %+v", got, p.Body)
	}
	proj := ProjectContextImages(ImageProjectionInput{Mode: ProjectTextOnly, Entries: es, Body: p.ProjectionBody()})
	if !proj.Entries[0].Modified || slices.ContainsFunc(proj.Entries[0].Node.Parts, func(p wire.Part) bool { _, ok := p.(wire.Image); return ok }) {
		t.Fatalf("snapshot image not projected: %+v", proj.Entries[0])
	}
	text := compileOf(t, push(timeline(wUser("u1", "hi")), wire.ContextEpochEntry{Text: "env"}), nil, 0)
	if got := text.ProjectionBody(); !slices.Equal(got, text.Body) {
		t.Fatalf("text snapshot joins the projection: %+v", got)
	}
}

// Only the current epoch shows, as the snapshot: a rebake that did not
// compact leaves one catalog in the request, deltas before the current
// epoch go with their epoch, and deltas after it stay in place.
func TestOnlyCurrentEpochShows(t *testing.T) {
	es := timeline(wUser("u1", "hi"))
	es = push(es, wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{Layout: ContextLayout}, Text: envText("catalog v1")})
	es = push(es, wAsst("a1", "ok"), wUser("u2", "more"))
	es = push(es, wire.ContextDeltaEntry{Text: envText("added v1")})
	es = push(es, wAsst("a2", "ok"), wUser("u3", "again"))
	es = push(es, wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{Layout: ContextLayout, Reason: "memory_scope_changed"}, Text: envText("catalog v2")})
	es = push(es, wire.ContextDeltaEntry{Text: envText("added v2")})
	es = push(es, wAsst("a3", "ok"))

	p := compileOf(t, es, nil, 0)
	if got := snapshotTexts(t, p.Snapshot); !slices.Equal(got, []string{envText("catalog v2")}) {
		t.Fatalf("snapshot = %q", got)
	}
	var shown []string
	for _, s := range p.Body {
		if id := idOf(es[s.Index]); id != "" {
			shown = append(shown, string(id))
		} else {
			shown = append(shown, wire.ContextText(es[s.Index].Entry))
		}
	}
	want := []string{"u1", "a1", "u2", "a2", "u3", envText("added v2"), "a3"}
	if !slices.Equal(shown, want) {
		t.Fatalf("body = %q, want %q", shown, want)
	}
}

// The summary request compiled over a cut before the current epoch shows
// the same snapshot as the main request, and its body drops the deltas
// before that epoch even though the epoch lies past the cut.
func TestSummaryRequestSharesTheSnapshot(t *testing.T) {
	es := timeline(wUser("u1", "hi"))
	es = push(es, wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{MemoryFragments: []string{"m1"}}, Text: envText("old")})
	es = push(es, wire.ContextDeltaEntry{Text: envText("old delta")}, wAsst("a1", "ok"))
	cut := len(es)
	es = push(es, wUser("u2", "more"))
	es = push(es, wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{MemoryFragments: []string{"m2"}}, Text: envText("new")})

	main, summary := compileOf(t, es, nil, 0), compileOf(t, es, nil, cut)
	if HashSnapshot(main.Snapshot) != HashSnapshot(summary.Snapshot) || main.HeaderHash != summary.HeaderHash {
		t.Fatal("summary snapshot differs from the main request's")
	}
	if got := snapshotTexts(t, summary.Snapshot); !slices.Equal(got, []string{envText("new\n\nm2")}) {
		t.Fatalf("summary snapshot = %q", got)
	}
	for _, s := range summary.Body {
		if wire.IsContextEntry(es[s.Index].Entry) {
			t.Fatalf("summary body shows context entry %d", s.Index)
		}
	}
}

// An epoch bound to a segment the request does not show is no snapshot,
// its memory included; the parent still shows it under its segment.
func TestHiddenEpochHasNoSnapshot(t *testing.T) {
	es := timeline(wUser("u1", "hi"), wAsst("a1", "ok"))
	seg := &convdomain.SegmentView{ID: "s1", UpTo: refOf(t, es, "a1"), Summary: "sum"}
	es = push(es, wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{SegmentID: "s1", MemoryFragments: []string{"m1"}}, Text: envText("compacted view")})
	es = push(es, wUser("u2", "next"))
	if p := compileOf(t, es, nil, 0); p.Snapshot != nil {
		t.Fatalf("fork without the segment shows %+v", p.Snapshot)
	}
	if p := compileOf(t, es, seg, 0); p.Snapshot == nil {
		t.Fatal("parent under the segment shows no snapshot")
	}
}

// Within an epoch the snapshot never changes, so a changed snapshot hash
// is drift; the header covers the snapshot.
func TestSnapshotHashIsPartOfTheHeader(t *testing.T) {
	ep := wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{MemoryFragments: []string{"m1"}}, Text: envText("env")}
	es := push(timeline(wUser("u1", "hi")), ep)
	p1 := compileOf(t, es, nil, 0)
	p2 := compileOf(t, push(es, wAsst("a1", "ok"), wUser("u2", "more")), nil, 0)
	if chk := CheckPrefixDrift(p1.PrefixState(), p2.PrefixState()); chk.Drifted || !chk.Allowed {
		t.Fatalf("appending turns drifted: %+v", chk)
	}
	ep.MemoryFragments = []string{"m2"}
	p3 := compileOf(t, push(timeline(wUser("u1", "hi")), ep), nil, 0)
	if p3.HeaderHash == p1.HeaderHash {
		t.Fatal("header hash ignores the snapshot")
	}
	chk := CheckPrefixDrift(p1.PrefixState(), p3.PrefixState())
	if !chk.Drifted || chk.Allowed || chk.Reason != PrefixUnexpectedDrift {
		t.Fatalf("snapshot change within the epoch = %+v, want unexpected drift", chk)
	}
}

// An epoch opened for an older layout is replaced once, as layout_upgrade;
// the new one records the current layout and needs no further rebake. A
// compat change in the same boundary wins, as its epoch must say tools
// changed, and records the layout too.
func TestOlderLayoutEpochRebakesOnce(t *testing.T) {
	read := makeSnap("Read", "read", 1)
	snaps := map[string]wire.ToolSnapshot{read.Hash: read}
	es := timeline(wUser("u1", "hi"))
	es = push(es, wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{
		Tools: []wire.ToolRef{{Name: "Read", Hash: read.Hash}}, Instructions: "sys", InstructionsHash: wire.InstructionsHash("sys"),
	}})
	in := ReconcileInput{Entries: es, Snapshots: snaps, DesiredTools: []wire.ToolSnapshot{read}, Instructions: "sys"}
	reason, ok := NeedsEpoch(FoldContext(es), in)
	if !ok || reason != wire.EpochReasonLayoutUpgrade {
		t.Fatalf("NeedsEpoch = (%q, %v), want layout_upgrade", reason, ok)
	}
	res := OpenEpoch(FoldContext(es), reason, in)
	if got := epochOf(t, res).Layout; got != ContextLayout {
		t.Fatalf("new epoch layout = %d, want %d", got, ContextLayout)
	}
	es = commitReconcile(t, es, snaps, res)
	in.Entries = es
	if reason, ok := NeedsEpoch(FoldContext(es), in); ok {
		t.Fatalf("rebaked again: %q", reason)
	}

	read2 := makeSnap("Read", "read", 2)
	snaps[read2.Hash] = read2
	old := timeline(wUser("u1", "hi"))
	old = push(old, wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{Tools: []wire.ToolRef{{Name: "Read", Hash: read.Hash}}}})
	compat := ReconcileInput{Entries: old, Snapshots: snaps, DesiredTools: []wire.ToolSnapshot{read2}}
	if reason, _ := NeedsEpoch(FoldContext(old), compat); reason != wire.EpochReasonCompatVersion {
		t.Fatalf("compat change on an older layout = %q, want compat_version", reason)
	}
}

// History an earlier server wrote: a compaction epoch recovered a skill,
// then a rebake in the same segment opened an epoch without it. After the
// upgrade the first request still carries the skill's instructions,
// because the layout_upgrade epoch recovers it again.
func TestUpgradeKeepsSkillsRecoveredBeforeIt(t *testing.T) {
	activate := makeSnap(toolsdomain.ToolActivateSkill, "activate", 1)
	snaps := map[string]wire.ToolSnapshot{activate.Hash: activate}
	body := skillContent("deploy", "deploy steps")
	es := timeline(
		userNode("u1", "start"),
		activateCallNode("a1", wire.ToolCall{CallID: "c1", Name: toolsdomain.ToolActivateSkill, Args: `{"name":"deploy"}`}),
		activateResultNode("t1", "c1", body, wire.ToolOK),
		wAsst("a2", "done"),
	)
	seg := &convdomain.SegmentView{ID: "s1", UpTo: refOf(t, es, "a2"), Summary: "sum"}
	tools := []wire.ToolRef{{Name: activate.Name, Hash: activate.Hash}}
	es = push(es, wire.ContextEpochEntry{
		ContextEpoch: wire.ContextEpoch{SegmentID: "s1", Tools: tools, Reason: wire.EpochReasonCompaction,
			RecoveredSkills: []wire.RecoveredSkill{{Name: "deploy", ContentHash: wire.SkillContentHash(body)}}},
		Text: envText("recovered: " + body),
	})
	es = push(es, userNode("u2", "next"), wAsst("a3", "ok"))
	es = push(es, wire.ContextEpochEntry{
		ContextEpoch: wire.ContextEpoch{SegmentID: "s1", Tools: tools, Reason: "memory_scope_changed"},
		Text:         envText("catalog only"),
	})
	es = push(es, userNode("u3", "go on"))

	in := ReconcileInput{Entries: es, Segment: seg, Snapshots: snaps, DesiredTools: []wire.ToolSnapshot{activate},
		CompactedSkills: []CompactedSkill{{Name: "deploy", Content: body}}}
	folded := FoldContext(es)
	reason, ok := NeedsEpoch(folded, in)
	if !ok || reason != wire.EpochReasonLayoutUpgrade {
		t.Fatalf("NeedsEpoch = (%q, %v), want layout_upgrade", reason, ok)
	}
	es = commitReconcile(t, es, snaps, OpenEpoch(folded, reason, in))
	p, err := CompileContext(CompileInput{Entries: es, Segment: seg, Snapshots: snaps})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(snapshotTexts(t, p.Snapshot), ""); !strings.Contains(got, "deploy steps") {
		t.Fatalf("first request after the upgrade lost the recovered skill:\n%s", got)
	}
	if got := ElideDuplicateSkill(es, seg, "deploy", body); !strings.Contains(got, "this is a NEW invocation") {
		t.Fatalf("re-activation against the current epoch = %q, want the NEW invocation note", got)
	}
}

// Elision points at recovered skills only when the current epoch holds
// them: an earlier epoch does not show any more.
func TestElideDuplicateSkillLooksAtTheCurrentEpochOnly(t *testing.T) {
	body := skillContent("deploy", "deploy steps")
	recovered := []wire.RecoveredSkill{{Name: "deploy", ContentHash: wire.SkillContentHash(body)}}
	withSkill := wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{RecoveredSkills: recovered}, Text: envText("recovered")}
	without := wire.ContextEpochEntry{Text: envText("catalog")}

	es := push(timeline(userNode("u1", "hi")), withSkill, without)
	if got := ElideDuplicateSkill(es, nil, "deploy", body); got != body {
		t.Fatalf("elided against an earlier epoch: %q", got)
	}
	es = push(timeline(userNode("u1", "hi")), without, withSkill)
	if got := ElideDuplicateSkill(es, nil, "deploy", body); !strings.Contains(got, "this is a NEW invocation") {
		t.Fatalf("current epoch's recovered skill not elided: %q", got)
	}
	truncated := withSkill
	truncated.RecoveredSkills = []wire.RecoveredSkill{{Name: "deploy", Truncated: true}}
	es = push(timeline(userNode("u1", "hi")), truncated)
	if got := ElideDuplicateSkill(es, nil, "deploy", body); got != truncatedReinvokePrefix("deploy")+body {
		t.Fatalf("truncated recovery = %q, want the re-invoke prefix", got)
	}
}

// PlanItemOf tells context entries from events, native and older forms
// alike; an injection without a payload is an event.
func TestPlanItemKinds(t *testing.T) {
	ep := wire.ContextEpochEntry{Text: "e"}
	d := wire.ContextDeltaEntry{Text: "d"}
	for _, tc := range []struct {
		e    wire.Entry
		want EntryKind
	}{
		{ep, EntryEpoch},
		{d, EntryDelta},
		{legacyNode(t, "e", ep), EntryEpoch},
		{legacyNode(t, "d", d), EntryDelta},
		{wire.Node{ID: kernel.NodeID("p"), Role: wire.RoleInjection, Parts: wire.Parts{wire.Text{Text: "profile"}}}, EntryEvent},
		{wUser("u", "hi"), EntryEvent},
	} {
		if got := PlanItemOf(wire.PathEntry{Entry: tc.e}).Kind; got != tc.want {
			t.Errorf("PlanItemOf(%T).Kind = %d, want %d", tc.e, got, tc.want)
		}
	}
}

// The note that the cloud space switched stays while turns that used the
// old space show: a later rebake in the same segment repeats it, whether a
// delta or an epoch told the switch, until a compaction folds those turns
// into the summary. Without a switch there is no note.
func TestRebakeRepeatsTheCloudSpaceSwitch(t *testing.T) {
	const note = "prior space:/ references belonged to another cloud space"
	read1, read2 := makeSnap(toolsdomain.ToolRead, "read", 1), makeSnap(toolsdomain.ToolRead, "read", 2)
	space := func(id string) wire.EnvState {
		return wire.EnvState{CloudSpace: wire.CloudSpaceState{Available: true, SpaceID: id}}
	}
	for _, tc := range []struct {
		name    string
		policy  RebakePolicy
		to      string
		compact bool
		want    bool
	}{
		{"switch told by a delta", nil, "B", false, true},
		{"switch told by an epoch", ScopeRebakePolicy, "B", false, true},
		{"no switch", nil, "A", false, false},
		{"switch compacted away", nil, "B", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snaps := map[string]wire.ToolSnapshot{}
			var seg *convdomain.SegmentView
			es := timeline(wUser("u1", "hi"))
			step := func(read wire.ToolSnapshot, env wire.EnvState) ReconcileResult {
				t.Helper()
				res := reconcile(ReconcileInput{Entries: es, Segment: seg, Snapshots: snaps,
					DesiredTools: []wire.ToolSnapshot{read}, Env: env, Policy: tc.policy})
				es = commitReconcile(t, es, snaps, res)
				return res
			}
			step(read1, space("A"))
			es = push(es, wAsst("a1", "wrote space:/notes.md"), wUser("u2", "more"))
			if res := step(read1, space(tc.to)); tc.to != "A" && !strings.Contains(strings.ToLower(wire.ContextText(res.Entry)), note) {
				t.Fatalf("the switch itself was not told: %+v", res)
			}
			es = push(es, wAsst("a2", "ok"), wUser("u3", "again"))
			if tc.compact {
				seg = &convdomain.SegmentView{ID: "s1", UpTo: refOf(t, es, "a2"), Summary: "sum"}
				if res := step(read1, space(tc.to)); res.Reason != wire.EpochReasonCompaction {
					t.Fatalf("reason = %q, want compaction", res.Reason)
				}
				es = push(es, wAsst("a3", "ok"), wUser("u4", "go on"))
			}
			res := step(read2, space(tc.to))
			if res.Reason != wire.EpochReasonCompatVersion {
				t.Fatalf("reason = %q, want compat_version", res.Reason)
			}
			if got := strings.Contains(epochOf(t, res).Text, note); got != tc.want {
				t.Fatalf("rebake has the switch note = %v, want %v:\n%s", got, tc.want, epochOf(t, res).Text)
			}
		})
	}
}

// The note that tool schemas changed stays while the turns before the
// compat_version epoch show: a later rebake in the same segment repeats it.
func TestRebakeRepeatsTheSchemaUpdate(t *testing.T) {
	const note = "Tool schemas have been updated"
	read1, read2 := makeSnap(toolsdomain.ToolRead, "read", 1), makeSnap(toolsdomain.ToolRead, "read", 2)
	snaps := map[string]wire.ToolSnapshot{}
	es := timeline(wUser("u1", "hi"))
	step := func(read wire.ToolSnapshot, policy RebakePolicy) ReconcileResult {
		t.Helper()
		res := reconcile(ReconcileInput{Entries: es, Snapshots: snaps, DesiredTools: []wire.ToolSnapshot{read}, Policy: policy})
		es = commitReconcile(t, es, snaps, res)
		return res
	}
	step(read1, nil)
	es = push(es, wAsst("a1", "ok"), wUser("u2", "more"))
	if res := step(read2, nil); res.Reason != wire.EpochReasonCompatVersion || !strings.Contains(epochOf(t, res).Text, note) {
		t.Fatalf("compat epoch = %+v, want the schema note", res)
	}
	es = push(es, wAsst("a2", "ok"), wUser("u3", "again"))
	res := step(read2, func(RebakeInput) (string, bool) { return "idle_ttl", true })
	if res.Reason != "idle_ttl" || !strings.Contains(epochOf(t, res).Text, note) {
		t.Fatalf("rebake after the compat epoch dropped the schema note:\n%s", epochOf(t, res).Text)
	}
}
