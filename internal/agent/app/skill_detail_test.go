package app

import (
	"errors"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
)

// Old skill_handler.go getSkill: the Tier 2 detail of a visible skill with
// its directory and resources, a user skill shadowing a global one; an
// unknown name is ErrUnknownSkill. allowed_tools is the field as written,
// split on whitespace.
func TestGetSkill(t *testing.T) {
	e := newEnv()
	e.global["ops"] = "---\nname: ops\ndescription: ops skill\nlicense: MIT\ncompatibility: unix\nmetadata:\n  team: infra\n  tier: \"2\"\nallowed-tools: Read Bash(git:*)\n---\nrun it"
	dirs := locatedGlobal{fakeGlobal: e.global, base: "/skills", res: map[domain.SkillName][]string{"ops": {"scripts/run.sh"}}}
	user := locatedUser{fakeUser: e.user, base: "files://u", res: map[domain.SkillName][]string{"pdf": {"assets/a.png"}}}
	uc := NewListSkills(dirs, user)
	got, err := uc.Get(ctx, alice, "ops")
	want := SkillDetail{Name: "ops", Description: "ops skill", Instruction: "run it", BasePath: "/skills/ops", License: "MIT",
		Compatibility: "unix", Metadata: map[string]string{"team": "infra", "tier": "2"}, AllowedTools: []string{"Read", "Bash(git:*)"},
		Resources: []string{"scripts/run.sh"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Get(ops) = %+v, %v\nwant %+v", got, err, want)
	}
	got, err = uc.Get(ctx, alice, "pdf")
	if err != nil || got.Description != "my pdf" || got.Instruction != "body of my pdf" || got.BasePath != "files://u/pdf" ||
		!reflect.DeepEqual(got.Resources, []string{"assets/a.png"}) {
		t.Fatalf("Get(pdf), user shadowing global = %+v, %v", got, err)
	}
	for _, name := range []domain.SkillName{"nope", "PDF"} {
		if _, err := uc.Get(ctx, alice, name); !errors.Is(err, domain.ErrUnknownSkill) {
			t.Fatalf("Get(%s) = %v, want ErrUnknownSkill", name, err)
		}
	}
}
