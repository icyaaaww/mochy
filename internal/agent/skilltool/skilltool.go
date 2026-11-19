// Package skilltool is the activate_skill tool: it loads the full
// instructions of a skill pinned in the run's Selection.
package skilltool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/agent/app"
	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
)

// Name is the tool's model-facing name.
const Name = "activate_skill"

// group is tools/domain.GroupSkills, spelled here because skilltool may not
// import tools: a run gets the tool by pinning at least one skill.
const group = "skills"

var errNoScope = errors.New("skilltool: called without a scope")

// Tool is activate_skill. The registered value has no catalog; the tools
// catalog shows the model For(sel), whose description lists the run's
// pinned skills.
type Tool struct {
	activate *app.ActivateSkill
	pins     []domain.SkillPin
}

var _ toolrt.Selective = Tool{}
var _ einotool.InvokableTool = Tool{}

func New(a *app.ActivateSkill) Tool { return Tool{activate: a} }

func (Tool) Traits() tool.Traits {
	return tool.Traits{Idempotent: tool.Yes, Yieldable: tool.No, Group: group}
}

// For is the tool as a run with sel sees it: the pinned skills' names and
// frozen descriptions, never their bodies. Pins it cannot read leave the
// catalog empty; activating one then reports why.
func (t Tool) For(sel tool.Selection) toolrt.Tool {
	pins, err := app.PinnedSkills(sel)
	if err != nil {
		pins = nil
	}
	t.pins = pins
	return t
}

func (t Tool) Info(context.Context) (*schema.ToolInfo, error) {
	names := make([]string, 0, len(t.pins))
	for _, p := range t.pins {
		names = append(names, string(p.Name))
	}
	return &schema.ToolInfo{
		Name: Name,
		Desc: "Load the full instructions for a skill.\n\n" + catalog(t.pins),
		ParamsOneOf: toolrt.Params(map[string]*schema.ParameterInfo{
			"name": {Type: schema.String, Desc: "The name of the skill to activate", Enum: names, Required: true},
		}),
	}, nil
}

// InvokableRun activates the named skill for the Scope's owner. Every
// failure is an error, which the dispatch layer turns into an error result.
func (t Tool) InvokableRun(ctx context.Context, args string, opts ...einotool.Option) (string, error) {
	sc, ok := toolrt.ScopeOf(opts...)
	if !ok {
		return "", errNoScope
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", fmt.Errorf("invalid arguments: %w", err)
	}
	if in.Name == "" {
		return "", errors.New("name is required")
	}
	a, err := t.activate.Load(ctx, sc.Owner, sc.Selection, domain.SkillName(in.Name))
	switch {
	case errors.Is(err, domain.ErrUnknownSkill):
		return "", fmt.Errorf("skill %q not found: %w", in.Name, err)
	case err != nil:
		return "", err
	}
	return Content(a), nil
}

// catalog is the <available_skills> block of the description: the pinned
// skills but those marked disable-model-invocation, which the name enum
// still offers (old BuildCatalogXML); empty when none is left.
func catalog(pins []domain.SkillPin) string {
	var b strings.Builder
	for _, p := range pins {
		if p.NoModelInvocation {
			continue
		}
		if b.Len() == 0 {
			b.WriteString("<available_skills>\n")
		}
		fmt.Fprintf(&b, "  <skill>\n    <name>%s</name>\n    <description>%s</description>\n  </skill>\n",
			xmlEscape(string(p.Name)), xmlEscape(p.Description))
	}
	if b.Len() == 0 {
		return ""
	}
	b.WriteString("</available_skills>\n\n" +
		"The skills listed above provide specialized instructions for specific tasks.\n" +
		"When a task matches a skill's description, call the activate_skill tool\n" +
		"with the skill's name to load its full instructions.\n" +
		"When a skill references relative paths, resolve them against the skill's\n" +
		"directory and use absolute paths in tool calls.")
	return b.String()
}

// Content wraps an activated skill for the model. A literal closing tag in
// the body is escaped so the body cannot end the block early.
func Content(a app.Activation) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<skill_content name=%q>\n", string(a.Name))
	b.WriteString(strings.ReplaceAll(a.Body, "</skill_content>", "&lt;/skill_content&gt;"))
	if a.BasePath != "" {
		b.WriteString("\n\nSkill directory: " + a.BasePath)
		b.WriteString("\nRelative paths in this skill are relative to the skill directory.")
	}
	if len(a.Resources) > 0 {
		b.WriteString("\n\n<skill_resources>\n")
		for _, r := range a.Resources {
			b.WriteString("  <file>" + xmlEscape(r) + "</file>\n")
		}
		b.WriteString("</skill_resources>")
	}
	b.WriteString("\n</skill_content>")
	return b.String()
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}
