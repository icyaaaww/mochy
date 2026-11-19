package app

import (
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/tool"
)

// Old TestAgentToolDescriptionListsDescribedPresets (the catalog): a run
// that may delegate freezes the owner's agents that describe themselves,
// their description on one line; a run that cannot delegate lists none.
func TestResolveFreezesTheDelegationCatalog(t *testing.T) {
	e := newEnv()
	e.groups = fakeGroups{"fs", "delegation"}
	described := spec("explore")
	described.Description = "Read-only codebase\nsearch"
	e.create(t, "explore", described)
	e.create(t, "plain", spec("plain"))
	for _, c := range []struct {
		groups []string
		want   []tool.Preset
	}{
		{[]string{"delegation"}, []tool.Preset{{ID: "explore", Name: "explore", Description: "Read-only codebase search"}}},
		{[]string{"fs"}, nil},
	} {
		in := domain.Spec{Mode: domain.ModeAgent, Model: "m1", ToolGroups: c.groups}
		cfg, r := e.resolveWith(t, domain.AgentChoice{Inline: &in}, domain.RunOverrides{})
		if len(cfg.Presets) != len(c.want) || len(c.want) > 0 && (cfg.Presets[0] != c.want[0] || r.Selection.Presets[0] != c.want[0]) {
			t.Fatalf("groups %v: catalog %+v, selection %+v", c.groups, cfg.Presets, r.Selection.Presets)
		}
	}
}
