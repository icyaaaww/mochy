package app

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/tool"
)

func TestListSkills(t *testing.T) {
	e := newEnv()
	skills, problems, err := NewListSkills(e.global, e.user).Do(ctx, alice)
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 2 || skills[0].Name != "pdf" || skills[0].Source != domain.SourceUser || skills[1].Name != "sql" {
		t.Fatalf("skills = %+v", skills)
	}
	if len(problems) != 1 || problems[0].Name != "broken" || !errors.Is(problems[0].Err, domain.ErrSkillManifest) {
		t.Fatalf("problems = %+v", problems)
	}
}

func TestListSkillsNilUserStore(t *testing.T) {
	e := newEnv()
	skills, problems, err := NewListSkills(e.global, nil).Do(ctx, alice)
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 2 || skills[0].Name != "pdf" || skills[0].Source != domain.SourceGlobal || skills[1].Name != "sql" {
		t.Fatalf("skills with nil UserSkills = %+v", skills)
	}
	if len(problems) != 0 {
		t.Fatalf("problems with nil UserSkills = %+v, want empty", problems)
	}
	detail, err := NewListSkills(e.global, nil).Get(ctx, alice, "sql")
	if err != nil || detail.Description != "global sql" {
		t.Fatalf("Get(sql) with nil UserSkills = %+v, %v", detail, err)
	}
}

func TestActivateSkill(t *testing.T) {
	resolvedSelection := func(e *env) tool.Selection {
		e.create(t, "p1", spec("A"))
		r, err := e.resolver().Do(ctx, "alice", domain.AgentChoice{PresetID: "p1"}, domain.RunOverrides{})
		if err != nil {
			t.Fatal(err)
		}
		return r.Selection
	}
	cases := []struct {
		name   string
		skill  domain.SkillName
		change func(e *env, sel *tool.Selection)
		body   string
		want   error
	}{
		{"selected and unchanged", "pdf", func(*env, *tool.Selection) {}, "body of my pdf", nil},
		{"global edit shadowed by user", "pdf", func(e *env, _ *tool.Selection) { e.global["pdf"] = skillMD("pdf", "v2") }, "body of my pdf", nil},
		{"user edit served live", "pdf", func(e *env, _ *tool.Selection) { e.user["alice"]["pdf"] = skillMD("pdf", "v2") }, "body of v2", nil},
		{"user removed falls back to global", "pdf", func(e *env, _ *tool.Selection) { delete(e.user["alice"], "pdf") }, "body of global pdf", nil},
		{"removed from both sources", "pdf", func(e *env, _ *tool.Selection) {
			delete(e.user["alice"], "pdf")
			delete(e.global, "pdf")
		}, "", domain.ErrUnknownSkill},
		{"not selected", "sql", func(*env, *tool.Selection) {}, "", domain.ErrUnknownSkill},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv()
			sel := resolvedSelection(e)
			c.change(e, &sel)
			body, err := NewActivateSkill(e.global, e.user).Do(ctx, "alice", sel, c.skill)
			if !errors.Is(err, c.want) || (c.want == nil) != (err == nil) {
				t.Fatalf("ActivateSkill = %v, want %v", err, c.want)
			}
			if body != c.body {
				t.Fatalf("body = %q, want %q", body, c.body)
			}
		})
	}
}
