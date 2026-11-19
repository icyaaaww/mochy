package domain

import "slices"

// GroupAliases maps the old system's tool group names to the native groups they
// became, so presets and requests saved with the old names keep working:
// runner held the file, shell and todo tools (the cloud transfer tools
// with them), agent the sub-agent tool. web and s3 kept their names.
var GroupAliases = map[string][]string{
	"runner": {"fs", "shell", "todo"},
	"agent":  {GroupDelegation},
}

// ExpandGroups is groups with each alias replaced by its native groups, in
// order and without repeats.
func ExpandGroups(groups []string) []string {
	var out []string
	for _, g := range groups {
		for _, x := range append([]string{g}, GroupAliases[g]...) {
			if _, alias := GroupAliases[x]; !alias && !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
	}
	return out
}

// Groups returns the distinct groups of the registered tools in name
// order, leaving out GroupSkills, which a run gets by pinning a skill.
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
