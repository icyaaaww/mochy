package domain

import (
	"errors"
	"reflect"
	"slices"
	"testing"
)

func groups(gs ...string) *[]string { return &gs }

// Ported from old agent_usecase_test.go
// TestAgentToolsDefaultToAllAvailableUnlessExplicitlyConfigured and
// TestAgentDefaultsOnlyIncludeAvailableToolsAndAreIndependent.
func TestDefaultSpec(t *testing.T) {
	registered := []string{"fs", "shell", "todo", "web"}
	avail := func(g string) bool { return slices.Contains(registered, g) }
	cases := []struct {
		name string
		in   *[]string
		want []string
	}{
		{"omitted enables all", nil, registered},
		{"explicit empty stays empty", groups(), []string{}},
		{"explicit subset", groups("shell"), []string{"shell"}},
		{"unavailable dropped", groups("web", "s3"), []string{"web"}},
		{"duplicates once", groups("fs", "fs"), []string{"fs"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := AgentDefaults{ToolGroups: c.in, Instructions: "be brief"}
			first := DefaultSpec(d, registered, avail)
			if !reflect.DeepEqual(first.ToolGroups, c.want) {
				t.Fatalf("tool groups = %#v, want %#v", first.ToolGroups, c.want)
			}
			if first.Thinking != "" || first.Skills == nil || first.Instructions != "be brief" || first.Mode != ModeAgent {
				t.Fatalf("defaults = %+v", first)
			}
			if err := ValidateSpec(first); err != nil {
				t.Fatalf("default spec invalid: %v", err)
			}
			if len(first.ToolGroups) > 0 {
				first.ToolGroups[0] = "changed"
				if again := DefaultSpec(d, registered, avail); !reflect.DeepEqual(again.ToolGroups, c.want) {
					t.Fatal("caller modified defaults")
				}
				if registered[0] != "fs" {
					t.Fatal("caller modified the registered groups")
				}
			}
		})
	}
}

func TestInlineSpecKeepsEmptyValues(t *testing.T) {
	in := Spec{Mode: ModeAgent, ToolGroups: []string{}}
	got := InlineSpec(in)
	if got.Name != InlineSpecName || got.Instructions != "" || got.Thinking != "" || len(got.ToolGroups) != 0 {
		t.Fatalf("inline = %+v", got)
	}
	if v := InlineView(Spec{}); v.Spec.Mode != ModeAgent || v.Ref.Kind != RefInline {
		t.Fatalf("inline view = %+v", v)
	}
}

// The agent built-in carries every registered group, as the old common
// agent did; neither built-in takes a deployment default.
func TestBuiltinsWithRegistered(t *testing.T) {
	reg := []string{"fs", "web"}
	bs := BuiltinsWith(reg)
	chat, _ := FindIn(bs, "builtin:chat")
	agent, _ := FindIn(bs, "builtin:agent")
	if chat.Spec.Instructions != "" || chat.Spec.Thinking != "" || len(chat.Spec.ToolGroups) != 0 || len(chat.Spec.Skills) != 0 {
		t.Fatalf("chat = %+v", chat.Spec)
	}
	if !reflect.DeepEqual(agent.Spec.ToolGroups, reg) || agent.Spec.Instructions != "" || agent.Spec.Thinking != "" || len(agent.Spec.Skills) != 0 {
		t.Fatalf("agent = %+v", agent.Spec)
	}
	for _, b := range bs {
		if err := ValidateSpec(b.Spec); err != nil {
			t.Fatalf("%s: %v", b.Ref.ID, err)
		}
	}
	reg[0] = "changed"
	if agent.Spec.ToolGroups[0] != "fs" {
		t.Fatal("built-in aliases the registered groups")
	}
	if !reflect.DeepEqual(BuiltinsWith(nil), Builtins()) {
		t.Fatal("nil registered changed the fixed built-ins")
	}
}

func TestCheckOrder(t *testing.T) {
	cur := []PresetID{"a", "b", "c"}
	cases := []struct {
		name  string
		cur   []PresetID
		order []PresetID
		ok    bool
	}{
		{"same set", cur, []PresetID{"c", "a", "b"}, true},
		{"empty", cur, nil, false},
		{"empty with no presets", nil, []PresetID{}, false},
		{"missing one", cur, []PresetID{"a", "b"}, false},
		{"unknown id", cur, []PresetID{"a", "b", "x"}, false},
		{"duplicate", cur, []PresetID{"a", "a", "b"}, false},
	}
	for _, c := range cases {
		err := CheckOrder(c.cur, c.order)
		if (err == nil) != c.ok {
			t.Fatalf("%s: CheckOrder = %v", c.name, err)
		}
		if err != nil && (!errors.Is(err, ErrInvalidOrder) || !errors.Is(err, ErrInvalidSpec)) {
			t.Fatalf("%s: error %v is not ErrInvalidOrder/ErrInvalidSpec", c.name, err)
		}
	}
}
