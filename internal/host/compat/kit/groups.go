package kit

import (
	"slices"

	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// Offered reports whether this process registered a tool group that name,
// a native group or an old group name, stands for.
func (a Agents) Offered(name string) bool {
	return slices.ContainsFunc(toolsdomain.ExpandGroups([]string{name}), func(g string) bool {
		return slices.Contains(a.Groups, g)
	})
}

// RunGroups are an agent_config's tools as the run selects them. An old
// group name this process registered nothing for is dropped: the old
// system always had it, so the old frontend sends it. Any other name
// passes through for resolution to check. The tools every run has need no
// group (tool.Traits.EveryRun).
func (a Agents) RunGroups(tools []string) []string {
	out := []string{}
	for _, t := range tools {
		if _, alias := toolsdomain.GroupAliases[t]; alias && !a.Offered(t) {
			continue
		}
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}
