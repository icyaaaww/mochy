package domain

import (
	"reflect"
	"testing"
)

func TestListAgentsInPositionOrder(t *testing.T) {
	mk := func(id PresetID, name string, pos int64) Preset {
		p, err := RestorePreset(PresetSnapshot{Owner: "o", ID: id, Version: 2, Spec: Spec{Name: name, Mode: ModeChat}})
		if err != nil {
			t.Fatal(err)
		}
		return p.AtPosition(pos)
	}
	user := []Preset{mk("p3", "A", 2), mk("p1", "Z", 0), mk("p2", "M", 1), mk("p4", "B", 2)}
	var got []PresetID
	for _, v := range ListAgents(nil, user)[0:] {
		got = append(got, v.Ref.ID)
	}
	if want := []PresetID{"p1", "p2", "p3", "p4"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	if user[0].ID() != "p3" {
		t.Fatal("ListAgents sorted the caller's slice")
	}
	moved := user[0].AtPosition(9)
	if moved.Position() != 9 || moved.Version() != 2 || user[0].Position() != 2 {
		t.Fatalf("AtPosition = %+v", moved.Snapshot())
	}
	next, _, err := moved.Update(Spec{Name: "A2", Mode: ModeChat})
	if err != nil || next.Position() != 9 {
		t.Fatalf("Update lost the position: %d %v", next.Position(), err)
	}
}

// allowed-tools splits on whitespace as written, patterns kept whole (old
// ParseAllowedTools).
func TestParseAllowedTools(t *testing.T) {
	cases := map[string][]string{
		"":                          nil,
		"Read Grep":                 {"Read", "Grep"},
		"Bash(git:*) Bash(ls) Read": {"Bash(git:*)", "Bash(ls)", "Read"},
		"  Read\tWrite \n":          {"Read", "Write"},
	}
	for in, want := range cases {
		if got := ParseAllowedTools(in); !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseAllowedTools(%q) = %#v, want %#v", in, got, want)
		}
	}
	s, err := NewSkill(SourceGlobal, nil, SkillFront{Name: "x", Description: "d", AllowedTools: "Read Bash(git:*)"}, "body")
	if err != nil || s.AllowedTools != "Read Bash(git:*)" {
		t.Fatalf("ParseSkill = %+v %v", s, err)
	}
}
