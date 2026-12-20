package wire

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/tool"
)

func nulNode() Node {
	const nul = "a\x00b"
	instr := nul
	modelInstr := nul
	return Node{ID: "n", Role: RoleTool, ClientID: nul, FinishReason: nul,
		Parts: Parts{ToolResult{CallID: "c1", Name: nul, Content: nul, File: &tool.FileState{Path: nul}},
			Text{Text: nul}, Reasoning{Text: nul, Signature: nul}, File{Key: "k", Name: nul},
			ToolCall{CallID: "c2", Name: nul, Args: nul}},
		Extras:  Extras{Origin: nul, Values: map[string]json.RawMessage{"k": json.RawMessage(`"a\u0000b"`)}},
		Notices: []tool.FileNotice{{Path: nul, Text: nul}},
		Display: json.RawMessage(`{"x":"a\u0000b"}`),
		ContextEpoch: &ContextEpoch{
			SegmentID:         nul,
			Tools:             []ToolRef{{Name: nul, Hash: nul}},
			DisabledTools:     []string{nul},
			Instructions:      nul,
			InstructionsHash:  nul,
			ModelInstructions: nul,
			MemoryFragments:   []string{nul},
			Env: EnvState{
				Skills:         []SkillSummary{{Name: nul, Description: nul}},
				SavedAgents:    []PresetSummary{{ID: nul, Name: nul, Description: nul}},
				CloudSpace:     CloudSpaceState{Available: true, SpaceID: nul, LastSpaceID: nul, HostScope: nul},
				WebMonth:       nul,
				MemoryEnabled:  true,
				MemorySections: []string{nul},
			},
			Reason: nul,
			RecoveredSkills: []RecoveredSkill{
				{Name: nul, ContentHash: nul, Truncated: true},
			},
		},
		ContextDelta: &ContextDelta{
			AddTools:             []ToolRef{{Name: nul, Hash: nul}},
			DisableTools:         []string{nul},
			EnableTools:          []string{nul},
			SetInstructions:      &instr,
			InstructionsHash:     nul,
			SetModelInstructions: &modelInstr,
			SkillsAdded:          []SkillSummary{{Name: nul, Description: nul}},
			SkillsUpdated:        []SkillSummary{{Name: nul, Description: nul}},
			SkillsRemoved:        []string{nul},
			AgentsAdded:          []PresetSummary{{ID: nul, Name: nul, Description: nul}},
			AgentsUpdated:        []PresetSummary{{ID: nul, Name: nul, Description: nul}},
			AgentsRemoved:        []string{nul},
			CloudSpace:           &CloudSpaceState{Available: true, SpaceID: nul, LastSpaceID: nul, HostScope: nul},
		},
	}
}

// A stored node holds no NUL, raw or escaped, in any text it stores.
func TestSanitizedStoresNoNUL(t *testing.T) {
	b, err := json.Marshal(Sanitized(nulNode()))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `\u0000`) || strings.IndexByte(string(b), 0) >= 0 {
		t.Fatalf("sanitized node holds NUL: %s", b)
	}
}

// The caller keeps its node: a writer that still shows the raw text sees
// it unchanged after storing the sanitized copy.
func TestSanitizedLeavesItsInputAlone(t *testing.T) {
	n := nulNode()
	Sanitized(n)
	if !reflect.DeepEqual(n, nulNode()) {
		t.Fatalf("Sanitized changed its input: %#v", n)
	}
}

// A node with nothing to replace is stored as it is.
func TestSanitizedKeepsCleanNode(t *testing.T) {
	n := Node{ID: "u", Role: RoleUser, Parts: Parts{Text{Text: "hi"}, Image{Key: "k", Mime: "image/png"}}}
	if got := Sanitized(n); !reflect.DeepEqual(got, n) {
		t.Fatalf("Sanitized = %#v, want %#v", got, n)
	}
}

// SanitizedEnv carries every field of EnvState: one it dropped would read
// as a change at every boundary and open a new epoch each time.
func TestSanitizedEnvKeepsEveryField(t *testing.T) {
	e := EnvState{
		Skills:      []SkillSummary{{Name: "s", Description: "d"}},
		SavedAgents: []PresetSummary{{ID: "a", Name: "n", Description: "d"}},
		ImageModels: []ImageModelSummary{{ID: "im", Name: "Img", Description: "d"}},
		CloudSpace:  CloudSpaceState{Available: true, SpaceID: "sp", LastSpaceID: "sp", HostScope: "h", ReadCloudOff: true},
		ExecEnv: &ExecEnvState{
			FocusKind: "persistent_workspace",
			FocusID:   "w_1",
			FocusName: "工作区",
			OS:        "linux", Arch: "amd64", Shell: "/bin/sh", WorkDir: "/work", Image: "debian:12",
			EnvLocked: true,
			Mounted:   []MountedEnv{{Kind: "user_machine", ID: "m1", Name: "Mac"}},
		},
		WebMonth:       "May 2026",
		MemoryEnabled:  true,
		MemorySections: []string{"home", "work"},
		MemoryReadOnly: true,
	}
	v := reflect.ValueOf(e)
	for i := range v.NumField() {
		if v.Field(i).IsZero() {
			t.Fatalf("EnvState.%s is zero; set every field here", v.Type().Field(i).Name)
		}
	}
	if got := SanitizedEnv(e); !reflect.DeepEqual(got, e) {
		t.Fatalf("SanitizedEnv = %#v, want %#v", got, e)
	}
}
