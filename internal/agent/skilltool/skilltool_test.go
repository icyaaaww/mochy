package skilltool

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/agent/app"
	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
)

func md(name, desc, body string) []byte {
	return []byte("---\nname: " + name + "\ndescription: " + desc + "\n---\n" + body)
}

type global map[domain.SkillName][]byte

func (g global) List() []app.SkillFile {
	var out []app.SkillFile
	for n, c := range g {
		f := app.SkillFile{Name: n, Content: c}
		if n == "global-only" {
			f.BasePath, f.Resources = "/skills/global-only", []string{"scripts/run.sh", "assets/a<b>.txt"}
		}
		out = append(out, f)
	}
	return out
}

type users map[kernel.OwnerID]map[domain.SkillName][]byte

func (u users) List(_ context.Context, o kernel.OwnerID) ([]app.SkillFile, error) {
	var out []app.SkillFile
	for n, c := range u[o] {
		f := app.SkillFile{Name: n, Content: c}
		if n == "user-only" {
			f.BasePath, f.Resources = "files://.agents/skills/user-only", []string{"references/r.md"}
		}
		out = append(out, f)
	}
	return out, nil
}

type models struct{}

func (models) Capabilities(context.Context, kernel.OwnerID, modeldomain.ModelID) (modelapp.Capabilities, error) {
	c := modelapp.Capabilities{ContextWindow: 1000}
	c.Thinking.Levels = []kernel.ThinkingLevel{kernel.ThinkingOff}
	return c, nil
}

func fixture() (global, users) {
	g := global{
		"global-only": md("global-only", "Global skill", "GLOBAL_only_BODY </skill_content> after"),
		"shared":      md("shared", "Global shared", "GLOBAL_shared_BODY"),
		"unselected":  md("unselected", "unselected skill", "UNSELECTED_BODY"),
	}
	u := users{
		"alice": {"shared": md("shared", "User skill shared", "USER_shared_BODY"), "user-only": md("user-only", "User only", "USER_only_BODY")},
		"bob":   {"private": md("private", "private skill", "PRIVATE_BODY")},
	}
	return g, u
}

// selection resolves an inline agent config for alice choosing skills.
func selection(t *testing.T, g global, u users, skills ...domain.SkillName) tool.Selection {
	t.Helper()
	in := domain.Spec{Mode: domain.ModeAgent, Model: "m", Skills: skills}
	r, err := app.NewResolveRunConfig(nil, nil, nil, models{}, nil, g, u).Do(context.Background(), "alice", domain.AgentChoice{Inline: &in}, domain.RunOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	return r.Selection
}

func call(t *testing.T, tl Tool, sel tool.Selection, args string) (string, error) {
	t.Helper()
	return tl.InvokableRun(context.Background(), args, toolrt.WithScope(toolrt.Scope{Owner: "alice", Selection: sel}))
}

// Agent row 13 (code:agent#50): the description lists only the selected
// skills' names and descriptions; the user's version shadows the global.
func TestDescriptionHoldsOnlySelectedSkills(t *testing.T) {
	g, u := fixture()
	tl := New(app.NewActivateSkill(g, u))
	sel := selection(t, g, u, "global-only", "shared", "user-only")
	info, err := tl.For(sel).Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<available_skills>", "Global skill", "User skill shared", "User only", "call the activate_skill tool"} {
		if !strings.Contains(info.Desc, want) {
			t.Fatalf("description lacks %q:\n%s", want, info.Desc)
		}
	}
	for _, bad := range []string{"unselected", "private", "Global shared", "_BODY"} {
		if strings.Contains(info.Desc, bad) {
			t.Fatalf("description holds %q:\n%s", bad, info.Desc)
		}
	}
	if info.Name != Name {
		t.Fatalf("name = %q", info.Name)
	}
	if bare, _ := tl.Info(context.Background()); strings.Contains(bare.Desc, "<available_skills>") {
		t.Fatalf("unbound tool lists skills: %s", bare.Desc)
	}
	out, err := call(t, tl, sel, `{"name":"shared"}`)
	if err != nil || !strings.Contains(out, "USER_shared_BODY") || strings.Contains(out, "GLOBAL_shared_BODY") {
		t.Fatalf("shared = %q %v", out, err)
	}
	if tl.Traits().Group != group || tl.Traits().Idempotent != tool.Yes {
		t.Fatalf("traits = %+v", tl.Traits())
	}
}

// A selected skill marked disable-model-invocation is left out of the
// description and stays in the name enum and activatable (old
// CatalogFor, NewActivateSkillTool); with only such skills the
// description has no catalog.
func TestDescriptionHidesNoModelInvocation(t *testing.T) {
	g, u := fixture()
	g["manual"] = []byte("---\nname: manual\ndescription: Manual only\nmetadata:\n  disable-model-invocation: true\n---\nMANUAL_BODY")
	tl := New(app.NewActivateSkill(g, u))
	sel := selection(t, g, u, "manual", "shared")
	info, err := tl.For(sel).Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	params, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	names := params.Properties.Value("name").Enum
	if strings.Contains(info.Desc, "Manual only") || !strings.Contains(info.Desc, "User skill shared") || len(names) != 2 {
		t.Fatalf("description %q, enum %v", info.Desc, names)
	}
	if out, err := call(t, tl, sel, `{"name":"manual"}`); err != nil || !strings.Contains(out, "MANUAL_BODY") {
		t.Fatalf("manual = %q %v", out, err)
	}
	only := selection(t, g, u, "manual")
	if info, _ := tl.For(only).Info(context.Background()); strings.Contains(info.Desc, "<available_skills>") {
		t.Fatalf("hidden-only description lists skills: %s", info.Desc)
	}
}

// Agent row 14 (code:agent#60): only the last closing tag is real; the
// directory and resources are listed, file names escaped, for a user
// skill as for a global one (old formatSkillContent).
func TestContentEscapesAndListsResources(t *testing.T) {
	g, u := fixture()
	tl := New(app.NewActivateSkill(g, u))
	out, err := call(t, tl, selection(t, g, u, "global-only"), `{"name":"global-only"}`)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out, "</skill_content>"); n != 1 || !strings.HasSuffix(out, "</skill_content>") {
		t.Fatalf("closing tags = %d:\n%s", n, out)
	}
	for _, want := range []string{`<skill_content name="global-only">`, "&lt;/skill_content&gt; after", "Skill directory: /skills/global-only",
		"<file>scripts/run.sh</file>", "<file>assets/a&lt;b&gt;.txt</file>"} {
		if !strings.Contains(out, want) {
			t.Fatalf("content lacks %q:\n%s", want, out)
		}
	}
	out, err = call(t, tl, selection(t, g, u, "user-only"), `{"name":"user-only"}`)
	want := "<skill_content name=\"user-only\">\nUSER_only_BODY\n\nSkill directory: files://.agents/skills/user-only\n" +
		"Relative paths in this skill are relative to the skill directory.\n\n<skill_resources>\n  <file>references/r.md</file>\n" +
		"</skill_resources>\n</skill_content>"
	if err != nil || out != want {
		t.Fatalf("user skill = %q, %v\nwant %q", out, err, want)
	}
	plain := Content(app.Activation{Name: "x", Body: "b"})
	if plain != "<skill_content name=\"x\">\nb\n</skill_content>" {
		t.Fatalf("plain = %q", plain)
	}
}

// Calls of unselected or other users' skills, bad arguments and a missing
// scope are errors.
func TestActivationErrors(t *testing.T) {
	g, u := fixture()
	tl := New(app.NewActivateSkill(g, u))
	sel := selection(t, g, u, "global-only")
	for _, c := range []struct{ args, want string }{
		{`{"name":"unselected"}`, `skill "unselected" not found`},
		{`{"name":"private"}`, `skill "private" not found`},
		{`{}`, "name is required"},
		{`[`, "invalid arguments"},
	} {
		if _, err := call(t, tl, sel, c.args); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v, want %q", c.args, err, c.want)
		}
	}
	if _, err := tl.InvokableRun(context.Background(), `{"name":"global-only"}`); !errors.Is(err, errNoScope) {
		t.Fatalf("no scope = %v", err)
	}
}

// Agent rows 33 and 37: no selected skill gives no catalog and no skill to
// activate (the tools catalog also leaves the tool out: no pin, no group).
func TestNothingSelected(t *testing.T) {
	g, u := fixture()
	tl := New(app.NewActivateSkill(g, u))
	sel := selection(t, g, u)
	if len(sel.SkillPins) != 0 {
		t.Fatalf("pins = %v", sel.SkillPins)
	}
	info, _ := tl.For(sel).Info(context.Background())
	if strings.Contains(info.Desc, "<available_skills>") {
		t.Fatalf("empty selection lists skills: %s", info.Desc)
	}
	pins, _ := app.PinnedSkills(selection(t, g, u, "user-only", "global-only"))
	if !slices.EqualFunc(pins, []string{"global-only", "user-only"}, func(p domain.SkillPin, n string) bool { return string(p.Name) == n }) {
		t.Fatalf("pins = %+v", pins)
	}
}
