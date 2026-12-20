package domain

import (
	"errors"
	"strings"
	"testing"
)

func agentSpec() Spec {
	return Spec{Name: "Helper", Mode: ModeAgent, ToolGroups: []string{"fs"}, Skills: []SkillName{"pdf"}}
}

func TestValidateSpec(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Spec)
		want error
	}{
		{"valid agent", func(*Spec) {}, nil},
		{"valid chat", func(s *Spec) { s.Mode, s.ToolGroups, s.Skills = ModeChat, nil, nil }, nil},
		{"unicode name", func(s *Spec) { s.Name = "助手 v_2-x" }, nil},
		{"empty model allowed", func(s *Spec) { s.Model = "" }, nil},
		{"empty name", func(s *Spec) { s.Name = "" }, ErrInvalidSpec},
		// Old agent_handler: any non-empty name.
		{"long name", func(s *Spec) { s.Name = strings.Repeat("a", 300) }, nil},
		{"name punctuation", func(s *Spec) { s.Name = "C++ 助手 (Go) v1.2 写作✍️" }, nil},
		{"bad mode", func(s *Spec) { s.Mode = "auto" }, ErrInvalidSpec},
		// Old thinking.Parse: auto, minimal and a ladder's own words.
		{"auto thinking", func(s *Spec) { s.Thinking = "auto" }, nil},
		{"minimal thinking", func(s *Spec) { s.Thinking = "minimal" }, nil},
		{"word thinking", func(s *Spec) { s.Thinking = "deep" }, nil},
		{"bad thinking", func(s *Spec) { s.Thinking = "Very Deep" }, ErrInvalidSpec},
		{"duplicate group", func(s *Spec) { s.ToolGroups = []string{"fs", "fs"} }, ErrInvalidSpec},
		{"empty group", func(s *Spec) { s.ToolGroups = []string{""} }, ErrInvalidSpec},
		{"duplicate skill", func(s *Spec) { s.Skills = []SkillName{"pdf", "pdf"} }, ErrInvalidSpec},
		{"empty skill name", func(s *Spec) { s.Skills = []SkillName{""} }, ErrInvalidSpec},
		{"chat with groups", func(s *Spec) { s.Mode, s.Skills = ModeChat, nil }, ErrModeConflict},
		{"chat with skills", func(s *Spec) { s.Mode, s.ToolGroups = ModeChat, nil }, ErrModeConflict},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := agentSpec()
			c.edit(&s)
			if err := ValidateSpec(s); !errors.Is(err, c.want) || (c.want == nil) != (err == nil) {
				t.Fatalf("ValidateSpec = %v, want %v", err, c.want)
			}
		})
	}
}

func TestNewPreset(t *testing.T) {
	cases := []struct {
		id   PresetID
		spec Spec
		want error
	}{
		{"p1", agentSpec(), nil},
		{"builtin:x", agentSpec(), ErrReservedID},
		{"a b", agentSpec(), ErrInvalidSpec},
		{"", agentSpec(), ErrInvalidSpec},
		{"p1", Spec{Name: "x", Mode: ModeChat, Skills: []SkillName{"a"}}, ErrModeConflict},
		{"p2", Spec{Name: "x", Mode: ModeAgent, EnvPolicy: EnvPolicyIsolated}, nil},
		{"p3", Spec{Name: "x", Mode: ModeAgent, EnvPolicy: "bogus"}, ErrInvalidSpec},
	}
	for _, c := range cases {
		p, ev, err := NewPreset("o1", c.id, c.spec)
		if !errors.Is(err, c.want) || (c.want == nil) != (err == nil) {
			t.Fatalf("NewPreset(%q) = %v, want %v", c.id, err, c.want)
		}
		if err == nil && (p.Version() != 1 || ev.Owner != "o1" || p.View().Ref != (PresetRef{RefUser, c.id, 1})) {
			t.Fatalf("NewPreset(%q) = %+v %+v", c.id, p.Snapshot(), ev)
		}
	}
}

func TestPresetUpdateAndRestore(t *testing.T) {
	p, _, _ := NewPreset("o1", "p1", agentSpec())
	next := agentSpec()
	next.Name = "Renamed"
	u, ev, err := p.Update(next)
	if err != nil || u.Version() != 2 || u.Spec().Name != "Renamed" || ev.Owner != "o1" {
		t.Fatalf("Update = %+v %v", u.Snapshot(), err)
	}
	if p.Version() != 1 {
		t.Fatal("Update mutated the receiver")
	}
	if _, _, err := p.Update(Spec{Name: "x", Mode: "bad"}); !errors.Is(err, ErrInvalidSpec) {
		t.Fatalf("invalid Update = %v", err)
	}
	r, err := RestorePreset(u.Snapshot())
	if err != nil || r.Version() != 2 || r.Spec().Name != "Renamed" {
		t.Fatalf("RestorePreset = %+v %v", r.Snapshot(), err)
	}
	if _, err := RestorePreset(PresetSnapshot{Owner: "o1", ID: "p1", Spec: agentSpec()}); err == nil {
		t.Fatal("RestorePreset accepted version 0")
	}
	s := u.Spec()
	s.ToolGroups[0] = "changed"
	if u.Spec().ToolGroups[0] != "fs" {
		t.Fatal("Spec() leaks internal slice")
	}
}

// A server-named preset ID is agent_ and 32 hex digits, passes the user ID
// rule, and is fresh on every call.
func TestNewPresetID(t *testing.T) {
	id := NewPresetID()
	if !strings.HasPrefix(string(id), "agent_") || len(id) != len("agent_")+32 {
		t.Fatalf("NewPresetID = %q, want agent_ and 32 hex digits", id)
	}
	if err := ValidateUserPresetID(id); err != nil {
		t.Fatalf("ValidateUserPresetID(%q) = %v", id, err)
	}
	if NewPresetID() == id {
		t.Fatal("two NewPresetID calls gave the same id")
	}
}
