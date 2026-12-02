package agents

import (
	"cmp"
	"slices"

	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// groupNames translates native tool groups into the old group names the old
// frontend shows as tool switches (old internal/biz/registry.go: runner,
// s3, web, agent; s3 and web kept their names). registered are this
// process's groups; client those every run gets anyway, which are no
// switch.
type groupNames struct {
	registered []string
	client     []string
}

func newGroupNames(registered, client []string) groupNames {
	return groupNames{registered: registered, client: client}
}

// aliases are the old names, the widest first, so a wider one claims a native
// group before a narrower one can: one native group shows under one old name.
func aliases() []string {
	out := make([]string, 0, len(toolsdomain.GroupAliases))
	for k := range toolsdomain.GroupAliases {
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(toolsdomain.GroupAliases[b]), len(toolsdomain.GroupAliases[a])), cmp.Compare(a, b))
	})
	return out
}

// names are groups, native or old, as old names in name order: an old name
// for each alias whose groups are all present and not yet shown, then each
// remaining native group under its own name. Client groups are left out.
func (g groupNames) names(groups []string) []string {
	have := toolsdomain.ExpandGroups(groups)
	shown := map[string]bool{}
	for _, c := range g.client {
		shown[c] = true
	}
	var out []string
	for _, a := range aliases() {
		xs := toolsdomain.GroupAliases[a]
		if len(xs) == 0 {
			continue
		}
		if !slices.ContainsFunc(xs, func(x string) bool { return !slices.Contains(have, x) || shown[x] }) {
			out = append(out, a)
			for _, x := range xs {
				shown[x] = true
			}
		}
	}
	for _, x := range have {
		if !shown[x] && x != toolsdomain.GroupSkills && x != toolsdomain.GroupInternal {
			out = append(out, x)
			shown[x] = true
		}
	}
	slices.Sort(out)
	return out
}

// registry is GET /registry/tools: every switch this process offers.
func (g groupNames) registry() []string { return g.names(g.registered) }

// known reports whether name is a switch registry lists or a native group of
// this process.
func (g groupNames) known(name string) bool {
	return slices.Contains(g.registry(), name) || slices.Contains(g.registered, name)
}
