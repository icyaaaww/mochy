package wire

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/tool"
)

var update = flag.Bool("update", false, "rewrite golden files")

var goldenEntries = []struct {
	name string
	e    Entry
}{
	{"root", Root{}},
	{"forked", Forked{Parent: "b0", At: NodeRef{"b0", 4}, Kind: BranchDelegate, Run: "r1"}},
	{"node_user", Node{ID: "n1", Role: RoleUser, Parts: Parts{Text{"hi"}, Image{Key: "k/1", Mime: "image/png"},
		File{Key: "k/2", Name: "a.txt", Mime: "text/plain"}}, Origin: Origin{Run: "r1"}, Annotations: Annotations{Sources: []SourceID{"web:1"}}}},
	// An image whose store failed keeps its bytes inline.
	{"node_user_inline_image", Node{ID: "n9", Role: RoleUser, Parts: Parts{Text{"look"}, Image{Mime: "image/png", Data: "aGk="}}}},
	{"node_assistant", Node{ID: "n2", Role: RoleAssistant, Parts: Parts{Reasoning{"think", "sig"}, Text{"ok"},
		ToolCall{CallID: "c1", Name: "Read", Args: `{"p":"x"}`}}, Origin: Origin{Run: "r1"},
		Extras: Extras{Origin: "openai:ch1", Values: map[string]json.RawMessage{"k": json.RawMessage(`{"a":1}`)}}}},
	// A call keeps the stream index its provider gave it, 0 included, and
	// stores none for a call that had none.
	{"node_assistant_calls", Node{ID: "n8", Role: RoleAssistant, Parts: Parts{
		ToolCall{CallID: "c1", Name: "Read", Args: "{}", Index: new(int)},
		ToolCall{CallID: "c2", Name: "Grep", Args: "{}", Index: func() *int { i := 5; return &i }()},
		ToolCall{CallID: "c3", Name: "Bash", Args: "{}"}}}},
	{"node_tool", Node{ID: "n3", Role: RoleTool, Parts: Parts{ToolResult{CallID: "c1", Name: "Read", Status: ToolOK,
		Content: "body", Spill: &tool.SpillRef{Path: "/s/e1", Bytes: 99}}}}},
	{"node_empty", Node{ID: "n4", Role: RoleInjection}},
	{"segment", Segment{UpTo: NodeRef{"b1", 9}, Summary: "sum"}},
	{"failure", Failure{Run: "r1", OnNode: "n2", Kind: runevent.FailureOutputTruncated}},
	{"node_turn_meta", Node{ID: "n5", Role: RoleAssistant, Parts: Parts{Text{"par"}}, Incomplete: true,
		ClientID: "1791459865651", Usage: &TokenUsage{Input: 10, CacheRead: 4, CacheWrite: 1, Output: 3, Reasoning: 2, Total: 13},
		Display: json.RawMessage(`{"ask_user_question":{"status":"answered"}}`)}},
	{"failure_full", Failure{Run: "r1", OnNode: "n2", Kind: runevent.FailureCreditsExhausted, Message: "余额不足",
		FinishReason: "length", Stop: &RunStop{Kind: "exhausted", Channel: "ch1", ProviderID: "p1", Error: "402",
			At: time.Date(2026, 10, 30, 1, 2, 3, 0, time.UTC)}}},
	// tool.FileState and tool.FileNotice keep their tags in package tool;
	// these lines pin every field of both.
	{"node_tool_file", Node{ID: "n6", Role: RoleTool, Parts: Parts{ToolResult{CallID: "c2", Name: "Read", Status: ToolOK,
		Content: "1\tx", File: &tool.FileState{World: "w1", Path: "/a.go", Version: "v1", Truncated: true,
			ReadOffset: 10, ReadLimit: 20, Invalid: true, Source: "c2"}}}}},
	{"node_notices", Node{ID: "n7", Role: RoleInjection, Parts: Parts{Text{"changed"}}, Notices: []tool.FileNotice{
		{World: "w1", Path: "/a.go", Baseline: "v1", Version: "v2", Text: "a.go changed", Source: "c2"}}}},
	{"node_context_epoch", Node{ID: "n10", Role: RoleInjection, Origin: Origin{Run: "r1"}, Parts: Parts{Text{"env"}},
		ContextEpoch: &ContextEpoch{
			SegmentID:        "b1:9",
			Tools:            []ToolRef{{Name: "Read", Hash: "abc123"}},
			DisabledTools:    []string{"Bash"},
			Instructions:     "be helpful",
			InstructionsHash: "hash1",
			MemoryFragments:  []string{"mem1"},
			Env: EnvState{
				Skills:      []SkillSummary{{Name: "pdf", Description: "read pdfs"}},
				SavedAgents: []PresetSummary{{ID: "p1", Name: "Reviewer", Description: "reviews code"}},
				CloudSpace:  CloudSpaceState{Available: true, SpaceID: "sp-a", LastSpaceID: "sp-a"},
				WebMonth:    "November 2026",
			},
			Reason: EpochReasonCompaction,
		}}},
	{"node_context_epoch_recovered_skills", Node{ID: "n13", Role: RoleInjection, Origin: Origin{Run: "r4"}, Parts: Parts{Text{"recovered"}},
		ContextEpoch: &ContextEpoch{
			SegmentID:        "b1:12",
			Tools:            []ToolRef{{Name: "activate_skill", Hash: "sk123"}},
			InstructionsHash: "hash4",
			Reason:           EpochReasonCompaction,
			RecoveredSkills: []RecoveredSkill{
				{Name: "deploy", ContentHash: "a1b2c3d4"},
				{Name: "audit", Truncated: true},
			},
		}}},
	{"node_context_delta", Node{ID: "n11", Role: RoleInjection, Origin: Origin{Run: "r2"}, Parts: Parts{Text{"delta"}},
		ContextDelta: &ContextDelta{
			AddTools:         []ToolRef{{Name: "Grep", Hash: "def456"}},
			DisableTools:     []string{"cloud_pull"},
			EnableTools:      []string{"Bash"},
			SetInstructions:  func() *string { s := "new prompt"; return &s }(),
			InstructionsHash: "hash2",
			SkillsAdded:      []SkillSummary{{Name: "sql", Description: "run sql"}},
			SkillsUpdated:    []SkillSummary{{Name: "pdf", Description: "read and split pdfs"}},
			SkillsRemoved:    []string{"old"},
			AgentsAdded:      []PresetSummary{{ID: "p2", Name: "Writer", Description: "writes docs"}},
			AgentsUpdated:    []PresetSummary{{ID: "p1", Name: "Reviewer", Description: "strict reviewer"}},
			AgentsRemoved:    []string{"p0"},
			CloudSpace:       &CloudSpaceState{Available: false, LastSpaceID: "sp-a"},
		}}},
	{"node_context_delta_instructions_only", Node{ID: "n12", Role: RoleInjection, Origin: Origin{Run: "r3"},
		ContextDelta: &ContextDelta{
			SetInstructions:  func() *string { s := ""; return &s }(),
			InstructionsHash: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		}}},
	{"context_epoch", ContextEpochEntry{Text: "env", ContextEpoch: ContextEpoch{
		SegmentID:        "b1:9",
		Tools:            []ToolRef{{Name: "Read", Hash: "abc123"}},
		DisabledTools:    []string{"Bash"},
		Instructions:     "be helpful",
		InstructionsHash: "hash1",
		MemoryFragments:  []string{"mem1"},
		Env: EnvState{
			Skills:      []SkillSummary{{Name: "pdf", Description: "read pdfs"}},
			SavedAgents: []PresetSummary{{ID: "p1", Name: "Reviewer", Description: "reviews code"}},
			CloudSpace:  CloudSpaceState{Available: true, SpaceID: "sp-a", LastSpaceID: "sp-a"},
			WebMonth:    "November 2026",
		},
		Reason: EpochReasonCompaction,
	}}},
	{"context_epoch_recovered_skills", ContextEpochEntry{Text: "recovered", ContextEpoch: ContextEpoch{
		SegmentID:        "b1:12",
		Tools:            []ToolRef{{Name: "activate_skill", Hash: "sk123"}},
		InstructionsHash: "hash4",
		Reason:           EpochReasonCompaction,
		RecoveredSkills: []RecoveredSkill{
			{Name: "deploy", ContentHash: "a1b2c3d4"},
			{Name: "audit", Truncated: true},
		},
	}}},
	{"context_delta", ContextDeltaEntry{Text: "delta", ContextDelta: ContextDelta{
		AddTools:         []ToolRef{{Name: "Grep", Hash: "def456"}},
		DisableTools:     []string{"cloud_pull"},
		EnableTools:      []string{"Bash"},
		SetInstructions:  func() *string { s := "new prompt"; return &s }(),
		InstructionsHash: "hash2",
		SkillsAdded:      []SkillSummary{{Name: "sql", Description: "run sql"}},
		SkillsUpdated:    []SkillSummary{{Name: "pdf", Description: "read and split pdfs"}},
		SkillsRemoved:    []string{"old"},
		AgentsAdded:      []PresetSummary{{ID: "p2", Name: "Writer", Description: "writes docs"}},
		AgentsUpdated:    []PresetSummary{{ID: "p1", Name: "Reviewer", Description: "strict reviewer"}},
		AgentsRemoved:    []string{"p0"},
		CloudSpace:       &CloudSpaceState{Available: false, LastSpaceID: "sp-a"},
		WebMonth:         "December 2026",
	}}},
	{"context_delta_instructions_only", ContextDeltaEntry{ContextDelta: ContextDelta{
		SetInstructions:  func() *string { s := ""; return &s }(),
		InstructionsHash: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
	}}},
}

// failureKinds are every runevent.FailureKind; stored failures keep the
// literal, so each one has a golden line.
var failureKinds = []runevent.FailureKind{
	runevent.FailureAuth, runevent.FailureRateLimited, runevent.FailureQuota, runevent.FailureUnavailable,
	runevent.FailureBadRequest, runevent.FailureContextOverflow, runevent.FailureContentFiltered,
	runevent.FailureOutputTruncated, runevent.FailureBudgetExhausted, runevent.FailureInterrupted, runevent.FailureInternal,
	runevent.FailureNoModelChannel, runevent.FailureUnknownChannel, runevent.FailureNoOtherChannel,
	runevent.FailureCreditsExhausted, runevent.FailureMachineUnavailable, runevent.FailureMachineDisconnected,
	runevent.FailureThinkingSignatureInvalid, runevent.FailureSubagentCapacity, runevent.FailureImageUndeliverable,
}

var goldenFacts = []struct {
	name string
	f    Fact
}{
	{"branch_forked", BranchForked{Owner: "o", Tree: "t", Branch: "b1", Parent: "b0", At: NodeRef{"b0", 3},
		Kind: BranchUser, Origin: ForkUser, Run: "r"}},
	{"branch_forked_root", BranchForked{Owner: "o", Tree: "t", Branch: "b0", Kind: BranchUser, Origin: ForkImport}},
	{"message_committed", MessageCommitted{Tree: "t", Branch: "b", From: 2, To: 3, Nodes: []CommittedNode{
		{Node: "n1", Role: RoleUser, Run: "r", Visible: true, Preview: "hi"}, {Node: "n2", Role: RoleTool}},
		Sources: []SourceID{"s1"}}},
	{"segment_committed", SegmentCommitted{Tree: "t", Branch: "b", Seq: 9, UpTo: NodeRef{"b", 8}}},
	{"title_set", TitleSet{Branch: "b", Text: "T", Source: TitleUser}},
	{"pin_set", PinSet{Branch: "b", Pinned: true, At: time.Date(2026, 10, 30, 1, 2, 3, 0, time.UTC)}},
	{"branch_deleted", BranchDeleted{Tree: "t", Branch: "b", Purgeable: []kernel.BranchID{"b", "c"}}},
	{"tree_deleted", TreeDeleted{Tree: "t", Owner: "o"}},
}

// TestGolden pins the stored bytes: every case must encode to its golden
// line, and every golden line must read back to the value. A failure here
// means stored history would change meaning; add a version instead.
func TestGolden(t *testing.T) {
	var buf bytes.Buffer
	check := func(name string, raw RawEntry, err error, want any, read func(RawEntry) (any, error)) {
		if err != nil {
			t.Fatalf("%s: encode: %v", name, err)
		}
		b, err := json.Marshal(raw)
		if err != nil {
			t.Fatal(err)
		}
		buf.WriteString(name + "\t" + string(b) + "\n")
		var back RawEntry
		if err := json.Unmarshal(b, &back); err != nil {
			t.Fatal(err)
		}
		got, err := read(back)
		if err != nil {
			t.Fatalf("%s: read: %v", name, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: read = %#v, want %#v", name, got, want)
		}
	}
	for _, c := range goldenEntries {
		raw, err := Encode(c.e)
		check("entry/"+c.name, raw, err, c.e, func(r RawEntry) (any, error) { return Upcast(r) })
	}
	for i, k := range failureKinds {
		f := Failure{Run: "r1", Kind: k}
		raw, err := Encode(f)
		check(fmt.Sprintf("entry/failure_kind_%02d", i), raw, err, f, func(r RawEntry) (any, error) { return Upcast(r) })
	}
	for _, c := range goldenFacts {
		raw, err := EncodeFact(c.f)
		check("fact/"+c.name, raw, err, c.f, func(r RawEntry) (any, error) { return UpcastFact(r) })
	}
	compareGolden(t, filepath.Join("testdata", "v1.golden"), buf.Bytes())
}

func compareGolden(t *testing.T, path string, got []byte) {
	t.Helper()
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		gl, wl := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
		for i := 0; i < len(gl) && i < len(wl); i++ {
			if gl[i] != wl[i] {
				t.Fatalf("%s line %d:\ngot  %s\nwant %s", path, i+1, gl[i], wl[i])
			}
		}
		t.Fatalf("%s: %d lines, want %d", path, len(gl), len(wl))
	}
}
