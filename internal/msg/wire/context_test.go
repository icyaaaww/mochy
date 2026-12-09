package wire

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tool"
)

// TestContextNodesWriteKindNodeV1AndRollbackCompatible verifies the rollback
// contract: ContextEpoch and ContextDelta are encoded as optional fields on
// KindNode v1 (RoleInjection) so the previous release's decoder ignores them
// without error while preserving Role, Origin, Parts, and empty Notices.
func TestContextNodesWriteKindNodeV1AndRollbackCompatible(t *testing.T) {
	// legacyNode mirrors the pre-context-epoch Node wire shape (no ContextEpoch
	// or ContextDelta fields). Standard json.Unmarshal must accept encoded nodes.
	type legacyNode struct {
		ID           kernel.NodeID     `json:"id"`
		Role         Role              `json:"role"`
		Parts        Parts             `json:"parts,omitempty"`
		Origin       Origin            `json:"origin,omitzero"`
		Annotations  Annotations       `json:"annotations,omitzero"`
		Extras       Extras            `json:"extras,omitzero"`
		Notices      []tool.FileNotice `json:"notices,omitempty"`
		Incomplete   bool              `json:"incomplete,omitempty"`
		Superseded   bool              `json:"superseded,omitempty"`
		ClientID     string            `json:"client_id,omitempty"`
		ContinuesRun bool              `json:"continues_run,omitempty"`
		Usage        *TokenUsage       `json:"usage,omitempty"`
		FinishReason string            `json:"finish_reason,omitempty"`
		ReasoningMs  int64             `json:"reasoning_ms,omitempty"`
		Timing       ContentTiming     `json:"timing,omitzero"`
		Display      json.RawMessage   `json:"display,omitempty"`
	}

	emptyInstr := ""
	cases := []struct {
		name string
		node Node
	}{
		{
			name: "epoch_with_text",
			node: Node{
				ID:     "e1",
				Role:   RoleInjection,
				Origin: Origin{Run: "r1"},
				Parts:  Parts{Text{Text: "initial env"}},
				ContextEpoch: &ContextEpoch{
					Tools:            []ToolRef{{Name: "Read", Hash: "h1"}},
					Instructions:     "sys",
					InstructionsHash: "ih1",
					Env:              EnvState{CloudSpace: CloudSpaceState{Available: true, SpaceID: "sp1", LastSpaceID: "sp1"}},
					Reason:           EpochReasonInitial,
				},
			},
		},
		{
			name: "epoch_empty_parts",
			node: Node{
				ID:     "e2",
				Role:   RoleInjection,
				Origin: Origin{Run: "r1"},
				ContextEpoch: &ContextEpoch{
					InstructionsHash: "ih0",
					Reason:           EpochReasonInitial,
				},
			},
		},
		{
			name: "epoch_with_recovered_skills",
			node: Node{
				ID:     "e3",
				Role:   RoleInjection,
				Origin: Origin{Run: "r2"},
				Parts:  Parts{Text{Text: "recovered skills"}},
				ContextEpoch: &ContextEpoch{
					SegmentID:        "b1:12",
					InstructionsHash: "ih2",
					Reason:           EpochReasonCompaction,
					RecoveredSkills: []RecoveredSkill{
						{Name: "deploy", ContentHash: SkillContentHash("<skill_content name=\"deploy\">\nsteps\n</skill_content>")},
						{Name: "audit", Truncated: true},
					},
				},
			},
		},
		{
			name: "delta_instructions_only_empty_string",
			node: Node{
				ID:     "d1",
				Role:   RoleInjection,
				Origin: Origin{Run: "r2"},
				ContextDelta: &ContextDelta{
					SetInstructions:  &emptyInstr,
					InstructionsHash: "ih0",
					WebMonth:         "November 2026",
				},
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			raw, err := Encode(c.node)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			if raw.Type != (EntryType{Kind: KindNode, Version: 1}) {
				t.Fatalf("encoded EntryType = %+v, want KindNode v1", raw.Type)
			}

			// Current release roundtrip preserves all fields, including empty-string SetInstructions pointer.
			back, err := Upcast(raw)
			if err != nil {
				t.Fatalf("Upcast: %v", err)
			}
			if !reflect.DeepEqual(back, c.node) {
				t.Fatalf("roundtrip mismatch:\ngot  %#v\nwant %#v", back, c.node)
			}

			// Previous release decoder ignores unknown context_epoch / context_delta fields cleanly.
			var prev legacyNode
			if err := json.Unmarshal(raw.Body, &prev); err != nil {
				t.Fatalf("previous-release unmarshal failed: %v", err)
			}
			if prev.ID != c.node.ID || prev.Role != RoleInjection || prev.Origin != c.node.Origin {
				t.Fatalf("legacy decoded header = (%s, %s, %+v), want (%s, %s, %+v)",
					prev.ID, prev.Role, prev.Origin, c.node.ID, RoleInjection, c.node.Origin)
			}
			if len(prev.Notices) != 0 {
				t.Fatalf("legacy decoded Notices = %+v, want empty", prev.Notices)
			}
			if !reflect.DeepEqual(prev.Parts, c.node.Parts) {
				t.Fatalf("legacy decoded Parts = %#v, want %#v", prev.Parts, c.node.Parts)
			}
		})
	}
}

func TestToolSnapshotJSONRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		snap ToolSnapshot
	}{
		{
			name: "with_params",
			snap: ToolSnapshot{
				Hash:          "deadbeef",
				Name:          "Read",
				Desc:          "Read a file",
				ParamsJSON:    json.RawMessage(`{"additionalProperties":false,"properties":{"path":{"type":"string"}},"required":["path"],"type":"object"}`),
				CompatVersion: 1,
			},
		},
		{
			name: "no_params",
			snap: ToolSnapshot{
				Hash:          "cafebabe",
				Name:          "Ping",
				Desc:          "No arguments",
				CompatVersion: 2,
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b, err := json.Marshal(c.snap)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			var got ToolSnapshot
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			if !reflect.DeepEqual(got, c.snap) {
				t.Fatalf("roundtrip = %#v, want %#v", got, c.snap)
			}
		})
	}
}

func TestEntryInstructionsHashAndWebMonthSanitize(t *testing.T) {
	empty := ""
	next := "be concise"
	cases := []struct {
		name string
		e    Entry
		hash string
		ok   bool
	}{
		{"empty legacy epoch", Node{Role: RoleInjection, ContextEpoch: &ContextEpoch{Instructions: ""}}, InstructionsHash(""), true},
		{"empty native epoch", ContextEpochEntry{}, InstructionsHash(""), true},
		{"empty SetInstructions delta", Node{Role: RoleInjection, ContextDelta: &ContextDelta{SetInstructions: &empty}}, InstructionsHash(""), true},
		{"pinned native delta", ContextDeltaEntry{ContextDelta: ContextDelta{SetInstructions: &next, InstructionsHash: "pinned"}}, "pinned", true},
		{"delta without SetInstructions", ContextDeltaEntry{ContextDelta: ContextDelta{InstructionsHash: "stray"}}, "", false},
		// The extractor only reads the payload: a folder skips superseded
		// nodes itself.
		{"superseded legacy epoch", Node{Role: RoleInjection, Superseded: true, ContextEpoch: &ContextEpoch{Instructions: "old"}}, InstructionsHash("old"), true},
		{"payload on a non-injection node", Node{Role: RoleUser, ContextEpoch: &ContextEpoch{Instructions: "old"}}, "", false},
		{"segment", Segment{}, "", false},
	}
	for _, c := range cases {
		if h, ok := EntryInstructionsHash(c.e); ok != c.ok || h != c.hash {
			t.Errorf("%s: EntryInstructionsHash = (%q, %v), want (%q, %v)", c.name, h, ok, c.hash, c.ok)
		}
	}
	clean := Sanitized(Node{
		ID:           "d1",
		Role:         RoleInjection,
		ContextDelta: &ContextDelta{WebMonth: "Nov\x00 2026"},
	})
	if clean.ContextDelta.WebMonth != "Nov\uFFFD 2026" {
		t.Fatalf("sanitized WebMonth = %q", clean.ContextDelta.WebMonth)
	}
}

func TestBranchForkedAndHostScopeRoundTrip(t *testing.T) {
	for _, origin := range []ForkOrigin{ForkDelegation, ForkOrigin("memory_maintenance")} {
		f := BranchForked{
			Owner:  "o1",
			Tree:   "t1",
			Branch: "b1",
			Kind:   BranchUser,
			Origin: origin,
			Run:    "r1",
		}
		raw, err := EncodeFact(f)
		if err != nil {
			t.Fatalf("EncodeFact(%q): %v", origin, err)
		}
		back, err := UpcastFact(raw)
		if err != nil {
			t.Fatalf("UpcastFact(%q): %v", origin, err)
		}
		if !reflect.DeepEqual(back, f) {
			t.Fatalf("BranchForked(%q) roundtrip = %#v, want %#v", origin, back, f)
		}
	}

	ep := Node{
		ID:     "e-host",
		Role:   RoleInjection,
		Origin: Origin{Run: "r2"},
		ContextEpoch: &ContextEpoch{
			InstructionsHash: "ih",
			Env: EnvState{
				CloudSpace: CloudSpaceState{Available: false, HostScope: "host-scope-1"},
			},
			Reason: EpochReasonInitial,
		},
	}
	rawEp, err := Encode(ep)
	if err != nil {
		t.Fatalf("Encode epoch: %v", err)
	}
	backEp, err := Upcast(rawEp)
	if err != nil {
		t.Fatalf("Upcast epoch: %v", err)
	}
	if !reflect.DeepEqual(backEp, ep) {
		t.Fatalf("epoch roundtrip = %#v, want %#v", backEp, ep)
	}
}

func TestSkillNoticeHelpers(t *testing.T) {
	if _, _, _, ok := SkillChangesOf(ContextDelta{DisableTools: []string{"Bash"}}); ok {
		t.Fatal("non-skill delta should report ok=false")
	}
	removed := []string{"zeta", "delta"}
	added, updated, gotRemoved, ok := SkillChangesOf(ContextDelta{
		SkillsAdded:   []SkillSummary{{Name: "b"}, {Name: "a"}},
		SkillsUpdated: []SkillSummary{{Name: "d"}, {Name: "c"}},
		SkillsRemoved: removed,
	})
	if !ok || !reflect.DeepEqual(added, []string{"a", "b"}) ||
		!reflect.DeepEqual(updated, []string{"c", "d"}) ||
		!reflect.DeepEqual(gotRemoved, []string{"delta", "zeta"}) {
		t.Fatalf("SkillChangesOf = (%v, %v, %v, %v)", added, updated, gotRemoved, ok)
	}
	if removed[0] != "zeta" {
		t.Fatalf("SkillChangesOf mutated caller slice: %v", removed)
	}

	if got := ContextFrozenText(ContextDeltaEntry{Text: "native delta"}); got != "native delta" {
		t.Fatalf("native ContextFrozenText = %q", got)
	}
	if got := ContextFrozenText(Node{Role: RoleInjection, Parts: Parts{Text{Text: "a"}, Image{Key: "k"}, Text{Text: "b"}}}); got != "ab" {
		t.Fatalf("legacy ContextFrozenText = %q", got)
	}
	if got := ContextFrozenText(Segment{Summary: "ignored"}); got != "" {
		t.Fatalf("segment ContextFrozenText = %q, want empty", got)
	}

	if !IsNoticeAnchor(RoleUser) || !IsNoticeAnchor(RoleAssistant) || IsNoticeAnchor(RoleTool) || IsNoticeAnchor(RoleInjection) {
		t.Fatal("IsNoticeAnchor mismatch")
	}
	if got := ContextNoticeID(NodeRef{Branch: "b1", Seq: 7}); got != "ctx:b1:7" {
		t.Fatalf("ContextNoticeID = %q, want ctx:b1:7", got)
	}
}
