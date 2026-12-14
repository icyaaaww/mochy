package domain

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func nativeEpoch(instructions string) wire.ContextEpochEntry {
	return wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{Instructions: instructions,
		Reason: wire.EpochReasonInitial}, Text: "env"}
}

func nativeDelta(set *string) wire.ContextDeltaEntry {
	return wire.ContextDeltaEntry{ContextDelta: wire.ContextDelta{SetInstructions: set}, Text: "changed"}
}

func legacyEpochNode(id, instructions string) wire.Node {
	return wire.Node{ID: kernel.NodeID(id), Role: wire.RoleInjection, Parts: wire.Parts{wire.Text{Text: "env"}},
		ContextEpoch: &wire.ContextEpoch{Instructions: instructions, Reason: wire.EpochReasonInitial}}
}

func legacyDeltaNode(id string, set *string) wire.Node {
	return wire.Node{ID: kernel.NodeID(id), Role: wire.RoleInjection, ContextDelta: &wire.ContextDelta{SetInstructions: set}}
}

func strp(s string) *string { return &s }

// A context entry is a closed point that is not a message: it takes no
// number, leaves the leaf on the last message, publishes no message fact,
// and advances LastClosed. It is refused while a call is open.
func TestContextEntryClosesWithoutLeafOrNumber(t *testing.T) {
	_, v := NewRootLog("o", "t", "a")
	v = mustAppend(t, v, text("n1", "q"))
	next, cs, facts, err := v.AppendNumbered(v.Head, lease("a"), []wire.Entry{nativeEpoch("sys"), text("n2", "again")}, nil, []int64{7})
	if err != nil {
		t.Fatal(err)
	}
	if cs[0].No != 0 || !cs[0].Closed || cs[1].No != 7 {
		t.Errorf("committed = %+v, want the epoch closed without a number and the node numbered 7", cs)
	}
	if len(facts) != 1 {
		t.Fatalf("facts = %+v, want one message fact", facts)
	}
	if m := facts[0].(wire.MessageCommitted); m.From != 4 || m.To != 4 || len(m.Nodes) != 1 || m.Nodes[0].Node != "n2" {
		t.Errorf("message fact = %+v, want only n2 at seq 4", m)
	}
	if next.Leaf != "n2" || next.LastClosed != ref("a", 4) {
		t.Errorf("view after the batch: leaf %q, last closed %v", next.Leaf, next.LastClosed)
	}

	only, cs, facts, err := v.Append(v.Head, lease("a"), []wire.Entry{nativeDelta(strp("x"))}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(facts) != 0 || !cs[0].Closed || only.Leaf != "n1" || only.LastClosed != ref("a", 3) || only.Head != 3 {
		t.Errorf("a lone delta: facts %+v, committed %+v, view %+v", facts, cs, only)
	}

	open := mustAppend(t, v, call("n3", "c1", "r1"))
	for _, e := range []wire.Entry{nativeEpoch("sys"), nativeDelta(nil)} {
		if _, _, _, err := open.Append(open.Head, lease("a"), []wire.Entry{e}, nil); !errors.Is(err, ErrToolCallOpen) {
			t.Errorf("%s over an open call: %v, want %v", e.Type().Kind, err, ErrToolCallOpen)
		}
	}
}

// A segment may end on a context entry of the same batch: the batch
// resolves it as the closed point it is.
func TestSegmentEndsOnContextEntryInBatch(t *testing.T) {
	_, v := NewRootLog("o", "t", "a")
	v = mustAppend(t, v, text("n1", "q"), asst("n2", "a"))
	next, _, _, err := v.Append(v.Head, lease("a"), []wire.Entry{nativeDelta(nil), text("n3", "q2"),
		seg(ref("a", 4), "sum")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if next.Segment == nil || next.Segment.Segment.UpTo != ref("a", 4) {
		t.Errorf("segment = %+v, want it to end at a:4", next.Segment)
	}
}

// FoldPath keeps context entries on the timeline without a number, and
// they advance LastClosed like a closed node.
func TestFoldPathKeepsContextEntries(t *testing.T) {
	a := raws(t, wire.Root{}, text("n1", "q"), nativeEpoch("sys"), asst("n2", "a"), nativeDelta(nil))
	s, err := FoldPath([]PrefixLog{{Prefix: PrefixRef{"a", 5}, Raw: a, Nos: []int64{0, 11, 0, 12, 0}}})
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	var nos []int64
	for _, e := range s.Entries {
		kinds = append(kinds, e.Entry.Type().Kind)
		nos = append(nos, e.No)
	}
	if want := []string{wire.KindNode, wire.KindContextEpoch, wire.KindNode, wire.KindContextDelta}; !reflect.DeepEqual(kinds, want) {
		t.Errorf("kinds = %v, want %v", kinds, want)
	}
	if want := []int64{11, 0, 12, 0}; !reflect.DeepEqual(nos, want) {
		t.Errorf("nos = %v, want %v", nos, want)
	}
	if s.LastClosed != ref("a", 5) {
		t.Errorf("last closed = %v, want a:5", s.LastClosed)
	}
}

// A delegate fork at a context entry logs the entry as the child's fork
// point, while the fact names the last message at or before it.
func TestDelegateForkFactNamesMessage(t *testing.T) {
	_, root := NewRootLog("o", "t", "a")
	root = mustAppend(t, root, text("n1", "q"), asst("n2", "a"))
	_, c, _, err := Fork(root, ClosedSite(ref("a", 2), 1), wire.BranchUser, "c", "r1")
	if err != nil {
		t.Fatal(err)
	}
	c = mustAppend(t, c, nativeEpoch("sys"), call("m1", "c1", "r2"))
	if c.LastClosed != ref("c", 2) {
		t.Fatalf("child's last closed = %v, want c:2", c.LastClosed)
	}
	site := ForkSite{At: c.LastClosed, Numbered: ref("a", 2), No: 1, LastClosed: c.LastClosed}
	g, d, fact, err := Fork(c, site, wire.BranchDelegate, "d", "r2")
	if err != nil {
		t.Fatal(err)
	}
	if f := g.(wire.Forked); f.At != ref("c", 2) || f.Parent != "c" {
		t.Errorf("genesis = %+v, want a fork of c at c:2", f)
	}
	want := wire.BranchForked{Owner: "o", Tree: "t", Branch: "d", Parent: "c", At: ref("a", 2), AtNo: 1,
		Kind: wire.BranchDelegate, Origin: wire.ForkDelegation, Run: "r2"}
	if fact != want {
		t.Errorf("fact = %+v, want %+v", fact, want)
	}
	if d.LastClosed != ref("c", 2) || len(d.OpenCalls) != 0 {
		t.Errorf("delegate view = %+v", d)
	}
}

// The instructions hash folds context entries of both kinds alike: the
// latest epoch, then a later delta that sets instructions; superseded
// legacy nodes are skipped and empty instructions hash to sha256("").
func TestBranchHistoryInstructionsHashAcrossKinds(t *testing.T) {
	ha, hb := wire.InstructionsHash("a"), wire.InstructionsHash("b")
	cases := []struct {
		name string
		es   []wire.Entry
		want string
	}{
		{"native epoch", []wire.Entry{nativeEpoch("a")}, ha},
		{"native epoch then native delta", []wire.Entry{nativeEpoch("a"), nativeDelta(strp("b"))}, hb},
		{"native delta without instructions", []wire.Entry{nativeEpoch("a"), nativeDelta(nil)}, ha},
		{"native delta with no epoch", []wire.Entry{nativeDelta(strp("b"))}, ""},
		{"legacy epoch", []wire.Entry{legacyEpochNode("e", "a")}, ha},
		{"legacy epoch then native delta", []wire.Entry{legacyEpochNode("e", "a"), nativeDelta(strp("b"))}, hb},
		{"native epoch then legacy delta", []wire.Entry{nativeEpoch("a"), legacyDeltaNode("d", strp("b"))}, hb},
		{"native epoch after legacy delta", []wire.Entry{legacyEpochNode("e", "x"), legacyDeltaNode("d", strp("y")), nativeEpoch("a")}, ha},
		{"superseded legacy delta", []wire.Entry{nativeEpoch("a"), func() wire.Entry {
			n := legacyDeltaNode("d", strp("b"))
			n.Superseded = true
			return n
		}()}, ha},
		{"superseded legacy epoch", []wire.Entry{nativeEpoch("a"), func() wire.Entry {
			n := legacyEpochNode("e", "b")
			n.Superseded = true
			return n
		}()}, ha},
		{"empty epoch instructions", []wire.Entry{nativeEpoch("")}, wire.InstructionsHash("")},
		{"empty delta instructions", []wire.Entry{nativeEpoch("a"), nativeDelta(strp(""))}, wire.InstructionsHash("")},
		{"stored hash wins", []wire.Entry{wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{Instructions: "a", InstructionsHash: "stored"}}}, "stored"},
	}
	for _, c := range cases {
		f := newTreeFixture(t)
		f.add("main", text("u1", "hi"))
		for _, e := range c.es {
			if n, ok := e.(wire.Node); ok {
				f.add("main", n)
			} else {
				f.put("main", e, 0)
			}
		}
		f.add("main", asst("a1", "yo"))
		h, err := BranchHistory(NewTreeMap("t", f.rows), f.logs, f.idx, "main")
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if h.InstructionsHash != c.want {
			t.Errorf("%s: InstructionsHash = %q, want %q", c.name, h.InstructionsHash, c.want)
		}
	}
}

// A child inherits its parent's native epoch through the fork point and
// its own native delta overrides it without touching the parent.
func TestBranchHistoryInstructionsHashInheritsNativeEpoch(t *testing.T) {
	f := newTreeFixture(t)
	f.add("main", text("u1", "hi"))
	f.put("main", nativeEpoch("a"), 0)
	at := NodeRef{Branch: "main", Seq: kernel.Seq(len(f.logs["main"]))}
	f.branch("child", "main", at, wire.BranchUser)
	f.put("child", nativeDelta(strp("b")), 0)
	f.add("child", text("u2", "more"))
	for b, want := range map[kernel.BranchID]string{"main": wire.InstructionsHash("a"), "child": wire.InstructionsHash("b")} {
		h, err := BranchHistory(NewTreeMap("t", f.rows), f.logs, f.idx, b)
		if err != nil {
			t.Fatal(err)
		}
		if h.InstructionsHash != want {
			t.Errorf("%s: InstructionsHash = %q, want %q", b, h.InstructionsHash, want)
		}
	}
}

// Context entries take no message number, so the rows a branch shows keep
// the numbers and parents they have without them.
func TestBranchHistoryRowsIgnoreContextEntries(t *testing.T) {
	type link struct{ no, parent int64 }
	rowsOf := func(withContext bool) []link {
		f := newTreeFixture(t)
		f.add("main", text("u1", "q1"))
		if withContext {
			f.put("main", nativeEpoch("a"), 0)
		}
		f.add("main", asst("a1", "r1"))
		if withContext {
			f.put("main", nativeDelta(strp("b")), 0)
		}
		f.add("main", text("u2", "q2"))
		f.add("main", asst("a2", "r2"))
		h, err := BranchHistory(NewTreeMap("t", f.rows), f.logs, f.idx, "main")
		if err != nil {
			t.Fatal(err)
		}
		var out []link
		for _, r := range h.Rows {
			out = append(out, link{r.No, r.ParentNo})
		}
		return out
	}
	plain, mixed := rowsOf(false), rowsOf(true)
	if len(plain) != 4 || !reflect.DeepEqual(plain, mixed) {
		t.Errorf("rows with context entries %v, without %v", mixed, plain)
	}
}

// A segment ending on a native context entry starts the context at the
// first message after it.
func TestBranchHistoryContextStartAfterContextEntry(t *testing.T) {
	f := newTreeFixture(t)
	f.add("main", text("u1", "q1"))
	f.add("main", asst("a1", "r1"))
	f.put("main", nativeDelta(nil), 0)
	end := NodeRef{Branch: "main", Seq: kernel.Seq(len(f.logs["main"]))}
	f.add("main", text("u2", "q2"))
	f.put("main", seg(end, "sum"), 0)
	h, err := BranchHistory(NewTreeMap("t", f.rows), f.logs, f.idx, "main")
	if err != nil {
		t.Fatal(err)
	}
	if h.ContextStart != f.nos["u2"] {
		t.Errorf("ContextStart = %d, want u2's %d", h.ContextStart, f.nos["u2"])
	}
}

// RekeyImport preserves native context entries verbatim, validates their tool
// refs, and remaps ContextEpochEntry.SegmentID using the same rule as legacy
// nodes: empty stays empty, non-empty without a preceding segment stays as-is,
// and non-empty after a segment remaps to the rekeyed segment ref.
func TestRekeyImportPreservesNativeContextEntries(t *testing.T) {
	var branch ImportContent
	src := []wire.Entry{
		text("s1", "q"),
		wire.ContextEpochEntry{
			ContextEpoch: wire.ContextEpoch{
				SegmentID:        "orphan:9",
				Tools:            []wire.ToolRef{{Name: "Read", Hash: "h1"}},
				Instructions:     "sys0",
				InstructionsHash: wire.InstructionsHash("sys0"),
				Reason:           wire.EpochReasonCompaction,
			},
			Text: "env0",
		},
		asst("s2", "a"),
		wire.ContextDeltaEntry{
			ContextDelta: wire.ContextDelta{
				AddTools:         []wire.ToolRef{{Name: "Write", Hash: "h2"}},
				SetInstructions:  strp("sys1"),
				InstructionsHash: wire.InstructionsHash("sys1"),
			},
			Text: "delta1",
		},
		text("s3", "kept"),        // index 4 -> source seq 6 (kept tail after UpTo)
		seg(ref("src", 5), "sum"), // index 5 -> target seq head+6; UpTo lands on native delta at source seq 5
		wire.ContextEpochEntry{
			ContextEpoch: wire.ContextEpoch{
				SegmentID:        "src:7",
				Tools:            []wire.ToolRef{{Name: "Read", Hash: "h1"}},
				Instructions:     "sys2",
				InstructionsHash: wire.InstructionsHash("sys2"),
				Reason:           wire.EpochReasonCompaction,
			},
			Text: "env2",
		},
		wire.ContextEpochEntry{
			ContextEpoch: wire.ContextEpoch{
				Instructions:     "sys3",
				InstructionsHash: wire.InstructionsHash("sys3"),
				Reason:           wire.EpochReasonCompatVersion,
			},
			Text: "env3",
		},
		wire.Failure{Run: "r1", OnNode: "s2", Kind: "unavailable"},
	}

	out, err := branch.RekeyImport(src, "target", 10, newID)
	if err != nil {
		t.Fatalf("RekeyImport: %v", err)
	}
	ep0, ok := out[1].(wire.ContextEpochEntry)
	if !ok || ep0.SegmentID != "orphan:9" || ep0.Text != "env0" {
		t.Fatalf("entry 1 = %#v, want verbatim native epoch preserving orphan SegmentID", out[1])
	}
	d1, ok := out[3].(wire.ContextDeltaEntry)
	if !ok || d1.Text != "delta1" || d1.SetInstructions == nil || *d1.SetInstructions != "sys1" {
		t.Fatalf("entry 3 = %#v, want verbatim native delta", out[3])
	}
	rekeyedSeg := out[5].(wire.Segment)
	if rekeyedSeg.UpTo != ref("target", 14) {
		t.Fatalf("rekeyed segment UpTo = %v, want target:14", rekeyedSeg.UpTo)
	}
	ep2, ok := out[6].(wire.ContextEpochEntry)
	if !ok || ep2.SegmentID != "target:16" || ep2.Text != "env2" {
		t.Fatalf("entry 6 = %#v, want SegmentID remapped to target:16", out[6])
	}
	if src[6].(wire.ContextEpochEntry).SegmentID != "src:7" {
		t.Fatalf("input ContextEpochEntry mutated: %q", src[6].(wire.ContextEpochEntry).SegmentID)
	}
	ep3, ok := out[7].(wire.ContextEpochEntry)
	if !ok || ep3.SegmentID != "" || ep3.Text != "env3" {
		t.Fatalf("entry 7 = %#v, want empty SegmentID preserved", out[7])
	}
	fail, ok := out[8].(wire.Failure)
	if !ok || fail.OnNode != out[2].(wire.Node).ID {
		t.Fatalf("failure OnNode = %q, want rekeyed s2 %q", fail.OnNode, out[2].(wire.Node).ID)
	}

	fresh, err := branch.RekeyImport(src, "root", 1, newID)
	if err != nil {
		t.Fatalf("RekeyImport(root): %v", err)
	}
	if err := ValidateImport("root", fresh); err != nil {
		t.Fatalf("ValidateImport: %v", err)
	}

	for _, tc := range []struct {
		name string
		e    wire.Entry
	}{
		{"epoch tool missing name", wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{Tools: []wire.ToolRef{{Hash: "h1"}}}}},
		{"epoch tool missing hash", wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{Tools: []wire.ToolRef{{Name: "Read"}}}}},
		{"delta tool missing name", wire.ContextDeltaEntry{ContextDelta: wire.ContextDelta{AddTools: []wire.ToolRef{{Hash: "h1"}}}}},
		{"delta tool missing hash", wire.ContextDeltaEntry{ContextDelta: wire.ContextDelta{AddTools: []wire.ToolRef{{Name: "Read"}}}}},
	} {
		if _, err := branch.RekeyImport([]wire.Entry{text("s1", "q"), tc.e}, "root", 1, newID); !errors.Is(err, ErrImportMalformed) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, ErrImportMalformed)
		}
	}

	openCall := []wire.Entry{text("u1", "q"), call("a1", "c1", "r1"), nativeEpoch("sys")}
	rekeyedOpen, err := branch.RekeyImport(openCall, "root", 1, newID)
	if err != nil {
		t.Fatalf("RekeyImport(open): %v", err)
	}
	if err := ValidateImport("root", rekeyedOpen); !errors.Is(err, ErrImportMalformed) {
		t.Errorf("native epoch over open call: err = %v, want %v", err, ErrImportMalformed)
	}
}

// An extra "text" field inside an embedded legacy context payload is ignored
// on decode, so NewImportKey produces the exact content hash computed by the
// prior release before native context entries existed.
func TestImportKeyIgnoresEmbeddedTextField(t *testing.T) {
	// Pinned digest produced by 528b338a for this exact user + legacy epoch
	// pair (both with and without the unknown embedded "text" field).
	const wantHash = "2afcfecdbf984ce3093eaf555bd7d5c194fca5196f538555bf3a8fa51890464c"

	ep := legacyEpochNode("e1", "sys")
	ep.ContextEpoch.InstructionsHash = wire.InstructionsHash("sys")
	plain := raws(t, text("s1", "q"), ep)
	withExtra := append([]wire.RawEntry(nil), plain...)
	var body map[string]any
	if err := json.Unmarshal(withExtra[1].Body, &body); err != nil {
		t.Fatal(err)
	}
	body["context_epoch"].(map[string]any)["text"] = "smuggled"
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	withExtra[1].Body = b

	k1, _, err := NewImportKey("src", "k", ImportContent{Raw: plain})
	if err != nil {
		t.Fatal(err)
	}
	k2, _, err := NewImportKey("src", "k", ImportContent{Raw: withExtra})
	if err != nil {
		t.Fatal(err)
	}
	if k1.ContentHash() != wantHash {
		t.Errorf("plain hash = %s, want pinned prior-release hash %s", k1.ContentHash(), wantHash)
	}
	if k2.ContentHash() != wantHash || k1 != k2 {
		t.Errorf("extra-text hash = %s (eq=%v), want pinned prior-release hash %s", k2.ContentHash(), k1 == k2, wantHash)
	}
}
