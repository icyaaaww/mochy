// Package app holds the tools use cases: registering the tool catalog,
// assembling each round's tool set, executing calls (Execute is the base
// toolrt.Exec), continuing background calls (AwaitCall is the base
// toolrt.AwaitFunc; AwaitBackground continues one for run's tools.await
// job, which commits how it ended), the todo reminder, and the general
// tools written once over execenv.
package app

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// Deps are what the catalog's use cases need beyond the tools themselves.
// Clock times YieldAfter and the foreground limit; Worlds reopens worlds
// for AwaitCall. YieldAfter is the wait of a call that can go to the
// background (its Scope has YieldNow) and sets none of its own; zero keeps
// such a call in the foreground until YieldNow fires.
type Deps struct {
	Clock      kernel.Clock
	Worlds     Worlds
	YieldAfter time.Duration
}

// Catalog is the frozen tool registry and the tools behind it. It is built
// once in main and read-only afterwards, so it is safe for concurrent use;
// the in-process calls gone to the background have their own lock.
type Catalog struct {
	reg    *domain.Registry[*schema.ToolInfo]
	tools  map[tool.ToolName]toolrt.Tool
	clock  kernel.Clock
	worlds Worlds
	yield  time.Duration
	web    bool
	// local are the in-process calls gone to the background (detach.go).
	local *localCalls
}

// RegisterTools registers every tool, freezes the registry and returns the
// catalog. A bad name, a duplicate, undeclared traits or a shape that does
// not match the traits fail startup.
func RegisterTools(ctx context.Context, d Deps, tools []toolrt.Tool) (*Catalog, error) {
	c := &Catalog{
		reg:    domain.NewRegistry[*schema.ToolInfo](),
		tools:  make(map[tool.ToolName]toolrt.Tool, len(tools)),
		clock:  d.Clock,
		worlds: d.Worlds,
		yield:  d.YieldAfter,
		local:  &localCalls{calls: map[kernel.ExecID]*detached{}},
	}
	for _, t := range tools {
		info, err := t.Info(ctx)
		if err != nil {
			return nil, fmt.Errorf("tools: info: %w", err)
		}
		_, intent := t.(toolrt.Intent)
		if err := c.reg.Register(info.Name, info, t.Traits(), domain.ToolShape{Intent: intent}); err != nil {
			return nil, err
		}
		c.tools[tool.ToolName(info.Name)] = t
		// A web-search tool is registered only when a backend is configured.
		c.web = c.web || t.Traits().Needs.Web
	}
	c.reg.Freeze()
	return c, nil
}

// caps are the configuration facts of a round with world w.
func (c *Catalog) caps(w execenv.World) domain.WorldCaps {
	caps := domain.WorldCaps{Web: c.web, Files: true}
	if w != nil {
		k := w.Capabilities()
		caps.FS, caps.Process = k.FS, k.Process
	}
	return caps
}

// AssembleToolSet returns the round's tools in the order the model sees
// them (domain.ToolSet): those sel chooses whose needs world (nil when the
// branch has none) satisfies.
func (c *Catalog) AssembleToolSet(sel tool.Selection, world execenv.World) []toolrt.Tool {
	set := domain.Assemble(c.reg, sel, c.caps(world))
	out := make([]toolrt.Tool, 0, len(set.Entries()))
	for _, e := range set.Entries() {
		out = append(out, c.shown(e.Name, sel))
	}
	return out
}

// shown is the tool as the model sees it under sel.
func (c *Catalog) shown(name tool.ToolName, sel tool.Selection) toolrt.Tool {
	t := c.tools[name]
	if s, ok := t.(toolrt.Selective); ok {
		return s.For(sel)
	}
	return t
}

// ToolEntry is a registered tool as GET /tools lists it.
type ToolEntry struct {
	Name  string     `json:"name"`
	Desc  string     `json:"desc"`
	Group string     `json:"group"`
	Modes []string   `json:"modes,omitempty"`
	Needs tool.Needs `json:"needs"`
}

// ListTools returns every registered tool in name order.
func (c *Catalog) ListTools() []ToolEntry {
	all := c.reg.All()
	out := make([]ToolEntry, 0, len(all))
	for _, e := range all {
		out = append(out, ToolEntry{
			Name: string(e.Name), Desc: e.Info.Desc, Group: e.Traits.Group,
			Modes: e.Traits.Modes, Needs: e.Traits.Needs,
		})
	}
	return out
}

// Describe returns the tools sel chooses, in the order the model sees
// them, with their traits keyed by name. It ignores the world, so every
// process gives the same set; a tool whose needs the round's world lacks
// fails at call time.
func (c *Catalog) Describe(sel tool.Selection) ([]toolrt.Tool, map[string]tool.Traits) {
	entries := domain.Select(c.reg, sel).Entries()
	tools := make([]toolrt.Tool, 0, len(entries))
	traits := make(map[string]tool.Traits, len(entries))
	for _, e := range entries {
		tools = append(tools, c.shown(e.Name, sel))
		traits[string(e.Name)] = e.Traits
	}
	return tools, traits
}

// Groups returns the tool groups this process registered, in name order:
// what "every tool" means for the agent defaults. The skill group is not
// one, since a run gets it by pinning skills.
func (c *Catalog) Groups() []string { return c.reg.Groups() }

// KnownGroups reports the first of groups that no registered tool belongs
// to. An old group name (domain.GroupAliases) is known when any group it
// stands for is registered.
func (c *Catalog) KnownGroups(groups []string) error {
	known := map[string]bool{}
	for _, e := range c.reg.All() {
		known[e.Traits.Group] = true
	}
	for _, g := range groups {
		if !slices.ContainsFunc(domain.ExpandGroups([]string{g}), func(x string) bool { return known[x] }) {
			return fmt.Errorf("%w: %s", domain.ErrUnknownToolGroup, g)
		}
	}
	return nil
}
