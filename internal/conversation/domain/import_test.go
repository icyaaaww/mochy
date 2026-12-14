package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/tool"
)

func newID(i int) kernel.NodeID { return kernel.NodeID(fmt.Sprintf("new%d", i)) }

func content(t *testing.T, es ...wire.Entry) ImportContent {
	return ImportContent{Raw: raws(t, es...)}
}

// The key hashes everything an import writes, the same however the client
// ordered its JSON, and changes with any of it (old
// TestConversationImportHashIsCanonicalAndContentSensitive).
func TestImportKeyHash(t *testing.T) {
	hash := func(c ImportContent) string {
		t.Helper()
		k, _, err := NewImportKey("src", "k", c)
		if err != nil {
			t.Fatal(err)
		}
		if k.Source() != "src" || k.Key() != "k" {
			t.Fatalf("key = %+v", k)
		}
		return k.ContentHash()
	}
	base := content(t, text("s1", "hello"))
	h := hash(base)
	if h == "" || hash(content(t, text("s1", "hello"))) != h {
		t.Fatal("the same content hashes differently")
	}
	reordered := base
	reordered.Raw = []wire.RawEntry{{Type: base.Raw[0].Type,
		Body: json.RawMessage(`{"parts":[{"text":"hello","t":"text"}],"role":"user","id":"s1"}`)}}
	if hash(reordered) != h {
		t.Error("JSON key order changed the hash")
	}
	at := time.Date(2024, 3, 4, 5, 6, 7, 0, time.UTC)
	for name, c := range map[string]ImportContent{
		"text":   content(t, text("s1", "changed")),
		"title":  {Raw: base.Raw, Title: "t"},
		"target": {Raw: base.Raw, Target: "b"},
		"time":   {Raw: base.Raw, At: []time.Time{at}},
	} {
		if hash(c) == h {
			t.Errorf("%s: other content, same hash", name)
		}
	}
	if hash(ImportContent{Raw: base.Raw, At: []time.Time{{}}}) != h {
		t.Error("a time the client did not give changed the hash")
	}
}

func TestImportPipeline(t *testing.T) {
	var branch ImportContent
	src := []wire.Entry{
		wire.Node{ID: "s1", Role: wire.RoleUser, Origin: wire.Origin{Run: "foreign"},
			Annotations: wire.Annotations{Sources: []wire.SourceID{"web"}}, Parts: wire.Parts{wire.Text{Text: "q"}}},
		wire.Node{ID: "s2", Role: wire.RoleAssistant, Origin: wire.Origin{Run: "foreign", Agent: "a", Mode: "agent", Model: "m"},
			Extras: wire.Extras{Origin: "o", Values: map[string]json.RawMessage{"sig": json.RawMessage(`"x"`)}},
			Parts:  wire.Parts{wire.Reasoning{Text: "think", Signature: "forged"}, wire.ToolCall{CallID: "c1", Name: "bash"}}},
		result("s3", "c1"),
		seg(ref("src", 2), "sum"),
		text("s4", "more"),
		wire.Failure{Run: "foreign", OnNode: "s4"},
	}
	_, entries, err := NewImportKey("src", "k", content(t, src...))
	if err != nil {
		t.Fatal(err)
	}
	out, err := branch.RekeyImport(entries, "b", 7, newID)
	if err != nil {
		t.Fatal(err)
	}
	n0, n1 := out[0].(wire.Node), out[1].(wire.Node)
	if n0.ID != "new0" || n0.Origin.Run != "" || len(n0.Annotations.Sources) != 1 {
		t.Errorf("rekeyed node = %+v", n0)
	}
	if n1.Origin != (wire.Origin{Agent: "a", Mode: "agent", Model: "m"}) || n1.Extras.Origin != "" || n1.Extras.Values != nil {
		t.Errorf("assistant origin %+v, extras %+v: want the run and the extras cleared", n1.Origin, n1.Extras)
	}
	if r := n1.Parts[0].(wire.Reasoning); r != (wire.Reasoning{Text: "think"}) {
		t.Errorf("reasoning = %+v, want the signature cleared", r)
	}
	if sig := entries[1].(wire.Node).Parts[0].(wire.Reasoning).Signature; sig != "forged" {
		t.Errorf("the input was changed: %q", sig)
	}
	// Source seq 2 is the first entry; after head 7 it lands at 8.
	if s := out[3].(wire.Segment); s.UpTo != ref("b", 8) {
		t.Errorf("rekeyed segment = %+v", s)
	}
	if f := out[5].(wire.Failure); f.OnNode != "new4" {
		t.Errorf("rekeyed failure = %+v", f)
	}
	fresh, err := branch.RekeyImport(entries, "root", 1, newID)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateImport("root", fresh); err != nil {
		t.Errorf("validate: %v", err)
	}
}

func TestImportRejects(t *testing.T) {
	var branch ImportContent
	cases := []struct {
		name    string
		entries []wire.Entry
	}{
		{"open call", []wire.Entry{text("s1", "q"), call("s2", "c1", "")}},
		{"forked", []wire.Entry{wire.Forked{Parent: "x"}}},
		{"root", []wire.Entry{wire.Root{}}},
		{"orphan", []wire.Entry{result("s1", "c1")}},
		{"repeated id", []wire.Entry{text("s1", "a"), text("s1", "b")}},
		{"failure on unknown", []wire.Entry{text("s1", "a"), wire.Failure{OnNode: "zz"}}},
		{"injection", []wire.Entry{text("s1", "a"), wire.Node{ID: "s2", Role: wire.RoleInjection, Parts: wire.Parts{wire.Text{Text: "hidden"}}}}},
	}
	for _, c := range cases {
		out, err := branch.RekeyImport(c.entries, "root", 1, newID)
		if err == nil {
			err = ValidateImport("root", out)
		}
		if !errors.Is(err, ErrImportMalformed) {
			t.Errorf("%s: err = %v, want ErrImportMalformed", c.name, err)
		}
	}
	one := raws(t, text("s1", "a"))
	for name, call := range map[string]func() error{
		"empty":     func() error { _, _, err := NewImportKey("src", "k", ImportContent{}); return err },
		"no key":    func() error { _, _, err := NewImportKey("src", "", ImportContent{Raw: one}); return err },
		"no source": func() error { _, _, err := NewImportKey("", "k", ImportContent{Raw: one}); return err },
		"times unpaired": func() error {
			_, _, err := NewImportKey("src", "k", ImportContent{Raw: one, At: make([]time.Time, 2)})
			return err
		},
	} {
		if err := call(); !errors.Is(err, ErrImportMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := []wire.RawEntry{{Type: wire.EntryType{Kind: wire.KindNode, Version: 7}, Body: []byte("{}")}}
	if _, _, err := NewImportKey("src", "k", ImportContent{Raw: bad}); !errors.Is(err, ErrImportMalformed) || !errors.Is(err, ErrUnknownEntryVersion) {
		t.Errorf("future version: %v", err)
	}
}

func TestImportReceiptMatch(t *testing.T) {
	r := ImportReceipt{Key: RestoreImportKey("src", "k", "h1")}
	if err := r.Match(RestoreImportKey("src", "k", "h1")); err != nil {
		t.Errorf("same content: %v", err)
	}
	if err := r.Match(RestoreImportKey("src", "k", "h2")); !errors.Is(err, ErrImportKeyConflict) {
		t.Errorf("other content: %v", err)
	}
}

// A time the client gave is kept; the others follow the import's time in
// entry order, a microsecond apart (old
// TestImportCreatedAtPreservesProvidedAndOrdersGeneratedValues).
func TestImportTimes(t *testing.T) {
	base := time.Date(2026, 7, 22, 10, 0, 0, 0, time.UTC)
	given := base.Add(-time.Hour)
	got := ImportTimes([]time.Time{{}, given, {}}, 3, base)
	if !got[0].Equal(base) || !got[1].Equal(given) || !got[2].Equal(base.Add(2*time.Microsecond)) {
		t.Fatalf("times = %v", got)
	}
	none := ImportTimes(nil, 2, base)
	if !none[0].Equal(base) || !none[1].After(none[0]) {
		t.Fatalf("generated times = %v, want ordered", none)
	}
}

// The old message columns: agent temporary is no agent; an assistant
// reply is in agent mode with an agent and in chat mode without; other
// roles have no mode.
func TestImportedOrigin(t *testing.T) {
	for _, c := range []struct {
		role         wire.Role
		model, agent string
		want         wire.Origin
	}{
		{wire.RoleAssistant, "m", "a1", wire.Origin{Model: "m", Agent: "a1", Mode: wire.ModeAgent}},
		{wire.RoleAssistant, "m", "", wire.Origin{Model: "m", Mode: wire.ModeChat}},
		{wire.RoleAssistant, "", TemporaryAgent, wire.Origin{Mode: wire.ModeChat}},
		{wire.RoleUser, "m", "a1", wire.Origin{Model: "m", Agent: "a1"}},
		{wire.RoleTool, "", TemporaryAgent, wire.Origin{}},
	} {
		if got := ImportedOrigin(c.role, c.model, c.agent); got != c.want {
			t.Errorf("%s %q %q = %+v, want %+v", c.role, c.model, c.agent, got, c.want)
		}
	}
}

func TestImportKeyIncludesToolSnapshotsCanonically(t *testing.T) {
	base := content(t, text("s1", "hello"))
	snapA := wire.ToolSnapshot{Hash: "aaa", Name: "Read", Desc: "read", CompatVersion: 1}
	snapB := wire.ToolSnapshot{Hash: "bbb", Name: "Grep", Desc: "grep", CompatVersion: 1}

	k0, _, err := NewImportKey("src", "k", base)
	if err != nil {
		t.Fatal(err)
	}
	c1 := base
	c1.ToolSnapshots = []wire.ToolSnapshot{snapA, snapB}
	k1, _, err := NewImportKey("src", "k", c1)
	if err != nil {
		t.Fatal(err)
	}
	if k1.ContentHash() == k0.ContentHash() {
		t.Fatal("adding ToolSnapshots did not change content hash")
	}

	c2 := base
	c2.ToolSnapshots = []wire.ToolSnapshot{snapB, snapA}
	k2, _, err := NewImportKey("src", "k", c2)
	if err != nil {
		t.Fatal(err)
	}
	if k2.ContentHash() != k1.ContentHash() {
		t.Fatal("reordering ToolSnapshots changed content hash")
	}

	bad := base
	bad.ToolSnapshots = []wire.ToolSnapshot{{Name: "Read"}}
	if _, _, err := NewImportKey("src", "k", bad); !errors.Is(err, ErrImportMalformed) {
		t.Fatalf("missing hash snapshot err = %v, want ErrImportMalformed", err)
	}
}

func TestRekeyImportAllowsContextEpochAndDelta(t *testing.T) {
	var branch ImportContent
	instr := "updated"
	ep2 := &wire.ContextEpoch{
		SegmentID:        "src:5",
		Tools:            []wire.ToolRef{{Name: "Read", Hash: "h1"}},
		Instructions:     "sys",
		InstructionsHash: "ih1",
		Reason:           wire.EpochReasonCompaction,
	}
	src := []wire.Entry{
		text("s1", "q"),
		wire.Node{
			ID:     "e1",
			Role:   wire.RoleInjection,
			Origin: wire.Origin{Run: "foreign"},
			Parts:  wire.Parts{wire.Text{Text: "env"}},
			ContextEpoch: &wire.ContextEpoch{
				Tools:            []wire.ToolRef{{Name: "Read", Hash: "h1"}},
				InstructionsHash: "ih0",
				Reason:           wire.EpochReasonInitial,
			},
		},
		wire.Node{ID: "s2", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "a"}}},
		seg(ref("src", 2), "sum"), // index 3 -> source seq 5 -> target seq head+4
		wire.Node{
			ID:           "e2",
			Role:         wire.RoleInjection,
			Origin:       wire.Origin{Run: "foreign"},
			ContextEpoch: ep2,
		},
		wire.Node{
			ID:     "d1",
			Role:   wire.RoleInjection,
			Origin: wire.Origin{Run: "foreign"},
			ContextDelta: &wire.ContextDelta{
				SetInstructions:  &instr,
				InstructionsHash: "ih2",
			},
		},
	}

	out, err := branch.RekeyImport(src, "target", 10, newID)
	if err != nil {
		t.Fatalf("RekeyImport: %v", err)
	}
	rekeyedE1 := out[1].(wire.Node)
	if rekeyedE1.Origin.Run != "" || rekeyedE1.ContextEpoch == nil {
		t.Fatalf("rekeyed e1 = %+v", rekeyedE1)
	}
	rekeyedE2 := out[4].(wire.Node)
	if rekeyedE2.ContextEpoch == nil || rekeyedE2.ContextEpoch.SegmentID != "target:14" {
		t.Fatalf("rekeyed e2 SegmentID = %q, want target:14", rekeyedE2.ContextEpoch.SegmentID)
	}
	if ep2.SegmentID != "src:5" {
		t.Fatalf("input ContextEpoch mutated: %q", ep2.SegmentID)
	}
	rekeyedD1 := out[5].(wire.Node)
	if rekeyedD1.Origin.Run != "" || rekeyedD1.ContextDelta == nil || rekeyedD1.ContextDelta.InstructionsHash != "ih2" {
		t.Fatalf("rekeyed d1 = %+v", rekeyedD1)
	}

	fresh, err := branch.RekeyImport(src, "root", 1, newID)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateImport("root", fresh); err != nil {
		t.Fatalf("ValidateImport: %v", err)
	}

	// Forked child branch compacting an ancestor node: Segment.UpTo.Branch names
	// the parent branch ("parent"), whereas ContextEpoch.SegmentID names the
	// child branch where the Segment entry sat ("child:9"). Linear tracking must
	// remap SegmentID onto the target branch's rekeyed Segment ref.
	forkedSrc := []wire.Entry{
		text("u1", "q"),
		wire.Node{ID: "a1", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "a"}}},
		seg(ref("parent", 3), "forked summary"), // index 2 -> target seq head+3
		wire.Node{
			ID:   "e_fork",
			Role: wire.RoleInjection,
			ContextEpoch: &wire.ContextEpoch{
				SegmentID:        "child:9",
				InstructionsHash: "ih_fork",
				Reason:           wire.EpochReasonCompaction,
			},
		},
	}
	rekeyedFork, err := branch.RekeyImport(forkedSrc, "imported", 4, newID)
	if err != nil {
		t.Fatalf("RekeyImport(forked): %v", err)
	}
	forkEpoch := rekeyedFork[3].(wire.Node)
	if forkEpoch.ContextEpoch == nil || forkEpoch.ContextEpoch.SegmentID != "imported:7" {
		t.Fatalf("forked epoch SegmentID = %q, want imported:7", forkEpoch.ContextEpoch.SegmentID)
	}

	// Reject malformed injection variants: dual-tagged, notices, and open-call placement.
	rejects := []struct {
		name    string
		entries []wire.Entry
	}{
		{"dual epoch and delta", []wire.Entry{
			wire.Node{ID: "x1", Role: wire.RoleInjection, ContextEpoch: &wire.ContextEpoch{}, ContextDelta: &wire.ContextDelta{}},
		}},
		{"epoch with notices", []wire.Entry{
			wire.Node{ID: "x2", Role: wire.RoleInjection, ContextEpoch: &wire.ContextEpoch{}, Notices: []tool.FileNotice{{Path: "/a"}}},
		}},
		{"user node carrying context epoch", []wire.Entry{
			wire.Node{ID: "x3", Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: "hi"}}, ContextEpoch: &wire.ContextEpoch{}},
		}},
		{"assistant node carrying context delta", []wire.Entry{
			text("u1", "go"),
			wire.Node{ID: "x4", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "ok"}}, ContextDelta: &wire.ContextDelta{}},
		}},
		{"delta between tool call and result", []wire.Entry{
			text("u1", "go"),
			call("a1", "c1", ""),
			wire.Node{ID: "d1", Role: wire.RoleInjection, ContextDelta: &wire.ContextDelta{DisableTools: []string{"Bash"}}},
			result("t1", "c1"),
		}},
	}
	for _, rc := range rejects {
		t.Run(rc.name, func(t *testing.T) {
			got, err := branch.RekeyImport(rc.entries, "root", 1, newID)
			if err == nil {
				err = ValidateImport("root", got)
			}
			if !errors.Is(err, ErrImportMalformed) {
				t.Fatalf("%s: err = %v, want ErrImportMalformed", rc.name, err)
			}
		})
	}
}
