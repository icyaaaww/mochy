//go:build darwin || linux

package app_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/app"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// skillTool stands for agent/skilltool: in the skill group, and shown with
// a description built from the Selection.
type skillTool struct{ desc string }

func (s skillTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "activate_skill", Desc: s.desc}, nil
}
func (skillTool) Traits() tool.Traits {
	return tool.Traits{Idempotent: tool.Yes, Yieldable: tool.No, Group: domain.GroupSkills}
}
func (skillTool) InvokableRun(context.Context, string, ...einotool.Option) (string, error) {
	return "activated", nil
}
func (skillTool) For(sel tool.Selection) toolrt.Tool {
	names := make([]string, 0, len(sel.SkillPins))
	for n := range sel.SkillPins {
		names = append(names, n)
	}
	slices.Sort(names)
	return skillTool{desc: "skills: " + strings.Join(names, ",")}
}

func skillEnv(t *testing.T) *env {
	return newEnv(t, append(generalTools(app.GeneralDeps{}), skillTool{}))
}

func TestCatalogGroupsAliasesAndSelective(t *testing.T) {
	e := skillEnv(t)
	if got := e.cat.Groups(); !slices.Equal(got, []string{app.GroupFS, app.GroupShell, app.GroupTodo}) {
		t.Fatalf("Groups = %v", got)
	}
	for _, g := range []string{"runner", app.GroupFS} {
		if err := e.cat.KnownGroups([]string{g}); err != nil {
			t.Fatalf("KnownGroups(%s) = %v", g, err)
		}
	}
	for _, g := range []string{"web", "agent", "s3", "nope"} {
		if err := e.cat.KnownGroups([]string{g}); !errors.Is(err, domain.ErrUnknownToolGroup) {
			t.Fatalf("KnownGroups(%s) = %v, want ErrUnknownToolGroup", g, err)
		}
	}
	sel := tool.Selection{Mode: "agent", Groups: []string{"runner"}, SkillPins: map[string]string{"b": "p", "a": "p"}}
	for name, tools := range map[string][]toolrt.Tool{"Describe": first(e.cat.Describe(sel)), "Assemble": e.cat.AssembleToolSet(sel, e.world)} {
		var desc string
		for _, tl := range tools {
			if info, _ := tl.Info(context.Background()); info.Name == "activate_skill" {
				desc = info.Desc
			}
		}
		if desc != "skills: a,b" {
			t.Fatalf("%s: activate_skill desc = %q", name, desc)
		}
		if names := toolNames(t, tools); !slices.Contains(names, app.ToolExecCommand) || !slices.Contains(names, "TodoWrite") {
			t.Fatalf("%s: runner did not select its tools: %v", name, names)
		}
	}
}

func first[A, B any](a A, _ B) A { return a }
