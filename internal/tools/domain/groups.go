package domain

import (
	"cmp"
	"slices"
)

// GroupAliases maps the old system's tool group names to the native groups they
// became, so presets and requests saved with the old names keep working:
// runner held the file, shell and todo tools (the cloud transfer tools
// with them), agent the sub-agent tool, and memories the dedicated memory
// tools the general file tools replaced, so it selects nothing more. web and
// s3 kept their names.
var GroupAliases = map[string][]string{
	"runner":   {"fs", "shell", "todo"},
	"agent":    {GroupDelegation, GroupSessions},
	"memories": nil,
}

// ExpandGroups is groups with each alias replaced by its native groups, in
// order and without repeats. GroupDelegation implies GroupSessions so saved
// presets listing only "delegation" retain ListSessions and ReadSession, while
// requesting "sessions" alone grants read-only session inspection without
// delegation or messaging tools.
func ExpandGroups(groups []string) []string {
	var out []string
	add := func(x string) {
		if _, alias := GroupAliases[x]; !alias && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	for _, g := range groups {
		for _, x := range append([]string{g}, GroupAliases[g]...) {
			add(x)
			if x == GroupDelegation {
				add(GroupSessions)
			}
		}
	}
	return out
}

// SwitchableGroups collapses registered or configured tool groups onto the
// switchable group names presented in the UI, preferring the widest alias in
// GroupAliases and excluding GroupSkills and client-mandatory groups.
func SwitchableGroups(groups, client []string) []string {
	have := ExpandGroups(groups)
	shown := map[string]bool{}
	for _, c := range client {
		shown[c] = true
	}
	aliases := make([]string, 0, len(GroupAliases))
	for k := range GroupAliases {
		aliases = append(aliases, k)
	}
	slices.SortFunc(aliases, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(GroupAliases[b]), len(GroupAliases[a])), cmp.Compare(a, b))
	})
	out := []string{}
	for _, a := range aliases {
		xs := GroupAliases[a]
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
		if !shown[x] && x != GroupSkills {
			out = append(out, x)
			shown[x] = true
		}
	}
	slices.Sort(out)
	return out
}

// Groups returns the distinct groups of the registered tools in name
// order, leaving out GroupSkills, which a run gets by naming skills.
func (r *Registry[I]) Groups() []string {
	var out []string
	for _, e := range r.All() {
		if e.Traits.Group != GroupSkills && !slices.Contains(out, e.Traits.Group) {
			out = append(out, e.Traits.Group)
		}
	}
	slices.Sort(out)
	return out
}
