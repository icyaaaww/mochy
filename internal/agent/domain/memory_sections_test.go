package domain

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// A memory section is named by its directory: one path segment, unique, and
// not a name memory keeps for itself (a leading underscore). A chat agent
// reads no memory, so it names none.
func TestValidateSpecMemorySections(t *testing.T) {
	cases := []struct {
		name     string
		sections []string
		mode     Mode
		want     error
	}{
		{"none", nil, ModeAgent, nil},
		{"several", []string{"work-mochy", "go_infra", "个人", "v1.2"}, ModeAgent, nil},
		{"duplicate", []string{"work", "work"}, ModeAgent, ErrInvalidSpec},
		{"empty", []string{""}, ModeAgent, ErrInvalidSpec},
		{"two segments", []string{"work/notes"}, ModeAgent, ErrInvalidSpec},
		{"backslash", []string{`work\notes`}, ModeAgent, ErrInvalidSpec},
		{"dot", []string{"."}, ModeAgent, ErrInvalidSpec},
		{"dot dot", []string{".."}, ModeAgent, ErrInvalidSpec},
		{"scheme", []string{"s3:work"}, ModeAgent, ErrInvalidSpec},
		{"control", []string{"wo\x00rk"}, ModeAgent, ErrInvalidSpec},
		{"newline", []string{"wo\nrk"}, ModeAgent, ErrInvalidSpec},
		{"reserved underscore", []string{"_global"}, ModeAgent, ErrInvalidSpec},
		{"chat with sections", []string{"work"}, ModeChat, ErrModeConflict},
		{"chat with an empty list", []string{}, ModeChat, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := agentSpec()
			s.MemorySections, s.Mode = c.sections, c.mode
			if c.mode == ModeChat {
				s.ToolGroups, s.Skills = nil, nil
			}
			if err := ValidateSpec(s); !errors.Is(err, c.want) || (c.want == nil) != (err == nil) {
				t.Fatalf("ValidateSpec = %v, want %v", err, c.want)
			}
		})
	}
}

func TestModeConflictNamesMemorySections(t *testing.T) {
	if !strings.Contains(ErrModeConflict.Error(), "memory sections") {
		t.Fatalf("ErrModeConflict = %q, want it to name memory sections", ErrModeConflict)
	}
}

// A stored preset owns its sections: neither the Spec it was given nor one
// it hands out aliases them.
func TestPresetSpecCopiesMemorySections(t *testing.T) {
	in := agentSpec()
	in.MemorySections = []string{"work", "home"}
	p, _, err := NewPreset("o1", "p1", in)
	if err != nil {
		t.Fatal(err)
	}
	in.MemorySections[0] = "changed"
	out := p.Spec()
	if !slices.Equal(out.MemorySections, []string{"work", "home"}) {
		t.Fatalf("preset sections = %v after the caller's edit", out.MemorySections)
	}
	out.MemorySections[0] = "changed"
	if p.Spec().MemorySections[0] != "work" || p.Snapshot().Spec.MemorySections[0] != "work" {
		t.Fatal("Spec() leaks the preset's sections")
	}
	r, err := RestorePreset(p.Snapshot())
	if err != nil || !slices.Equal(r.Spec().MemorySections, []string{"work", "home"}) {
		t.Fatalf("RestorePreset = %+v, %v", r.Snapshot(), err)
	}
}

// A client that predates the sections sends none (nil): the current ones
// stay, unless the result is a chat Spec, which may hold none. An explicit
// empty list clears them, and a list replaces them.
func TestKeepMemorySections(t *testing.T) {
	cur := agentSpec()
	cur.MemorySections = []string{"work"}
	chat := Spec{Name: "C", Mode: ModeChat}
	cases := []struct {
		name string
		in   Spec
		want []string
	}{
		{"unset keeps", agentSpec(), []string{"work"}},
		{"empty clears", func() Spec { s := agentSpec(); s.MemorySections = []string{}; return s }(), []string{}},
		{"list replaces", func() Spec { s := agentSpec(); s.MemorySections = []string{"home"}; return s }(), []string{"home"}},
		{"unset chat holds none", chat, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := KeepMemorySections(c.in, cur)
			if !slices.Equal(got.MemorySections, c.want) || (got.MemorySections == nil) != (c.want == nil) {
				t.Fatalf("KeepMemorySections = %#v, want %#v", got.MemorySections, c.want)
			}
			if err := ValidateSpec(got); err != nil {
				t.Fatalf("ValidateSpec(KeepMemorySections) = %v", err)
			}
		})
	}
	got := KeepMemorySections(agentSpec(), cur)
	got.MemorySections[0] = "changed"
	if cur.MemorySections[0] != "work" {
		t.Fatal("KeepMemorySections aliases the current sections")
	}
}

// A run freezes its agent's sections; a chat run of the same agent is
// admitted and loads none.
func TestResolveMemorySections(t *testing.T) {
	base := userView("m1", "high")
	base.Spec.MemorySections = []string{"work", "home"}
	catalog := []Skill{{Name: "pdf"}}
	cfg, err := Resolve(base, nil, RunOverrides{}, caps, catalog)
	if err != nil || !slices.Equal(cfg.MemorySections, []string{"work", "home"}) {
		t.Fatalf("Resolve = %+v, %v", cfg.MemorySections, err)
	}
	cfg, err = Resolve(base, nil, RunOverrides{Chat: true}, caps, catalog)
	if err != nil || cfg.Mode != ModeChat || len(cfg.MemorySections) != 0 {
		t.Fatalf("chat Resolve = %+v, %v", cfg, err)
	}
	d := draftWith(t, "m1", "high")
	ds := d.Spec()
	ds.MemorySections = []string{"draft-only"}
	nd, _, err := d.Edit(ds)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = Resolve(base, &nd, RunOverrides{}, caps, catalog)
	if err != nil || !slices.Equal(cfg.MemorySections, []string{"draft-only"}) {
		t.Fatalf("draft Resolve = %+v, %v", cfg.MemorySections, err)
	}
}
