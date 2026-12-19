package domain

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/tool"
)

// GroupSkills is the group of skill tools: a run gets it when its selection
// names at least one skill, not by naming the group.
const GroupSkills = "skills"

// GroupImage is the image-generation tool group.
const GroupImage = "image"

// GroupSessions is the read-only cross-session inspection group (ListSessions,
// ReadSession), included in the "agent" alias for foreground runs and selectable
// independently without delegation/messaging tools.
const GroupSessions = "sessions"

// ToolActivateSkill is the skill activation tool's model-facing name.
const ToolActivateSkill = "activate_skill"

// ToolUseEnvironment is the environment switching tool's model-facing name.
const ToolUseEnvironment = "use_environment"

// ToolGenerateImage is the image-generation tool's model-facing name.
const ToolGenerateImage = tool.GenerateImage

// Names of the monitor tools: Monitor starts a monitor, MonitorList lists
// the tree's monitors, MonitorOutput reads a stream monitor's output.
const (
	ToolMonitor       = "Monitor"
	ToolMonitorList   = "MonitorList"
	ToolMonitorOutput = "MonitorOutput"
)

// ToolSet is the tools of one round in model order (modelOrder), so the
// same input always gives the same order and the prompt cache stays stable.
type ToolSet[I any] struct {
	entries []Entry[I]
	index   map[tool.ToolName]int
}

// Entries returns the set in model order.
func (s ToolSet[I]) Entries() []Entry[I] { return s.entries }

// Lookup returns the entry named name if it is in the set.
func (s ToolSet[I]) Lookup(name string) (Entry[I], bool) {
	i, ok := s.index[tool.ToolName(name)]
	if !ok {
		return Entry[I]{}, false
	}
	return s.entries[i], true
}

// Selected reports whether sel chooses a tool with traits t: chat mode selects
// no tools; otherwise an EveryRun tool is always selected, and any other tool
// requires its Modes to be empty or hold sel.Mode and its group to be selected,
// directly or through an old name in GroupAliases (skill tools when sel names
// at least one skill).
func Selected(t tool.Traits, sel tool.Selection) bool {
	if sel.Mode == "chat" {
		return false
	}
	if t.EveryRun {
		return true
	}
	if len(t.Modes) > 0 && !slices.Contains(t.Modes, sel.Mode) {
		return false
	}
	if t.Group == GroupSkills {
		return len(sel.Skills) > 0
	}
	return slices.Contains(ExpandGroups(sel.Groups), t.Group)
}

// GroupWeb is the web tools' group, which also brings the readers marked
// brought in modelOrder.
const GroupWeb = "web"

// GroupFS is the file tools' group: Read of an environment path or a
// space:/ reference needs it.
const GroupFS = "fs"

// HasGroup reports whether sel selects group, directly or through an old
// name in GroupAliases.
func HasGroup(sel tool.Selection, group string) bool {
	return slices.Contains(ExpandGroups(sel.Groups), group)
}

// AgentReadsAttachments reports whether an agent run gets Read for its
// attachment:/ references without the file tools: its main model sees
// images, or it generates them and checks the results.
func AgentReadsAttachments(sel tool.Selection) bool {
	return sel.Mode == "agent" && (sel.MainAcceptsImages || HasGroup(sel, GroupImage))
}

// AgentPullsAttachments reports whether an agent run can pull conversation
// attachments into its execution environment via cloud_pull: cloud space tools
// are enabled on the deployment, the run is in agent mode, and it selected the
// fs tool group (directly or via the legacy runner alias).
func AgentPullsAttachments(sel tool.Selection, cloudSpaceEnabled bool) bool {
	return cloudSpaceEnabled && sel.Mode == "agent" && HasGroup(sel, GroupFS)
}

// GroupDelegation is the group of the sub-agent tool (old "agent").
const GroupDelegation = "delegation"

// slot is a place in modelOrder. brought marks a reader that comes with
// the selection when it does not choose the reader itself: the web group
// brings Read and Grep so the model can read a web result saved to the
// environment, and AgentReadsAttachments brings Read.
type slot struct {
	name    tool.ToolName
	brought bool
}

// modelOrder is the order the old system gave the model its tools in, as
// the request prefix the prompt cache keys on: the tool groups, the runner
// group's tools first (exec_command, use_environment, query_environments,
// Read, Edit, Write, Glob, Grep, update_plan, cloud_pull, cloud_push,
// cloud_tree), the agent group's Agent, the s3 group's object tools, and
// the web group's next
// (WebSearch, WebFetch, and Read and Grep when runner had not brought
// them); then generate_image; then activate_skill; then the tools every
// run has: the background tools (TaskStop, write_stdin) and AskUserQuestion
// last. A tool not listed follows them all, in name order. The names are
// spelled here because their owners sit above this package.
var modelOrder = []slot{
	{name: ToolExecCommand}, {name: ToolUseEnvironment}, {name: "query_environments"},
	{name: "Read"}, {name: "Edit"}, {name: "Write"}, {name: "Delete"}, {name: "Glob"}, {name: "Grep"}, {name: ToolUpdatePlan},
	{name: ToolCloudPull}, {name: ToolCloudPush}, {name: ToolCloudTree}, {name: "Agent"},
	{name: ToolGetDownloadURL}, {name: ToolGetObjectInfo}, {name: ToolDeleteObject},
	{name: "WebSearch"}, {name: "WebFetch"}, {name: "Read", brought: true}, {name: "Grep", brought: true},
	{name: ToolGenerateImage},
	{name: ToolActivateSkill},
	{name: ToolTaskStop}, {name: ToolWriteStdin},
	{name: "AskUserQuestion"},
}

// Select returns the tools sel chooses, and the readers it brings, in
// modelOrder. It ignores Needs: execution checks world availability at call
// time.
func Select[I any](reg *Registry[I], sel tool.Selection) ToolSet[I] {
	all := reg.All()
	web := slices.ContainsFunc(all, func(e Entry[I]) bool { return e.Traits.Group == GroupWeb && Selected(e.Traits, sel) })
	attach := AgentReadsAttachments(sel)
	type ranked struct {
		e    Entry[I]
		rank int
	}
	var picked []ranked
	for _, e := range all {
		direct := Selected(e.Traits, sel)
		brought := !direct && slices.Contains(modelOrder, slot{e.Name, true}) && (web || (attach && e.Name == ToolRead))
		if direct || brought {
			picked = append(picked, ranked{e, modelRank(slot{e.Name, brought})})
		}
	}
	slices.SortStableFunc(picked, func(a, b ranked) int { return cmp.Compare(a.rank, b.rank) })
	s := ToolSet[I]{index: map[tool.ToolName]int{}}
	for i, p := range picked {
		s.entries = append(s.entries, p.e)
		s.index[p.e.Name] = i
	}
	return s
}

// modelRank is the slot's place in modelOrder; every unlisted tool shares
// the place after it, where All's name order decides.
func modelRank(sl slot) int {
	if i := slices.Index(modelOrder, sl); i >= 0 {
		return i
	}
	return len(modelOrder)
}

func sortEntries[I any](es []Entry[I]) {
	slices.SortFunc(es, func(a, b Entry[I]) int { return cmp.Compare(a.Name, b.Name) })
}

// CallArgs is a call's arguments with blank ones read as {}: some models
// send "" for a tool whose parameters are all optional.
func CallArgs(args string) string {
	if strings.TrimSpace(args) == "" {
		return "{}"
	}
	return args
}

// Admit checks that name is in the round's set and args is a JSON object.
// Whether args fit the schema is each tool's own judgement.
func Admit[I any](set ToolSet[I], name, args string) (Entry[I], error) {
	e, ok := set.Lookup(name)
	if !ok {
		return Entry[I]{}, fmt.Errorf("%w: %q", ErrToolNotInSet, name)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(args), &obj); err != nil || obj == nil {
		return e, ErrInvalidArgs
	}
	return e, nil
}
