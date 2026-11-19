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
		{"pinned and unchanged", "pdf", func(*env, *tool.Selection) {}, "body of my pdf", nil},
		{"global edit does not matter", "pdf", func(e *env, _ *tool.Selection) { e.global["pdf"] = skillMD("pdf", "v2") }, "body of my pdf", nil},
		// Old skill_tool.go: the run keeps the skill it started with.
		{"content changed", "pdf", func(e *env, _ *tool.Selection) { e.user["alice"]["pdf"] = skillMD("pdf", "v2") }, "body of my pdf", nil},
		{"content removed", "pdf", func(e *env, _ *tool.Selection) { delete(e.user["alice"], "pdf") }, "body of my pdf", nil},
		{"not pinned", "sql", func(*env, *tool.Selection) {}, "", domain.ErrUnknownSkill},
		{"bad pin", "pdf", func(_ *env, s *tool.Selection) { s.SkillPins["pdf"] = "nowhere" }, "", ErrInvalidSnapshot},
		{"earlier source:hash pin", "pdf", func(_ *env, s *tool.Selection) {
			p, _ := decodePin("pdf", s.SkillPins["pdf"])
			s.SkillPins["pdf"] = string(p.Source) + ":" + string(p.Hash)
		}, "body of my pdf", nil},
		{"earlier pin without body reads the current one", "pdf", func(e *env, s *tool.Selection) {
			p, _ := decodePin("pdf", s.SkillPins["pdf"])
			s.SkillPins["pdf"] = string(p.Source) + ":" + string(p.Hash)
			e.user["alice"]["pdf"] = skillMD("pdf", "v2")
		}, "", domain.ErrSkillChanged},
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
