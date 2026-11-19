package domain

import (
	"slices"

	"github.com/mochyai/mochy/internal/kernel"
)

// AgentDefaults is the deployment's agent default configuration. A nil
// ToolGroups means every tool group this process registered; a pointer to an
// empty list means none. An empty Thinking is automatic (the model default).
type AgentDefaults struct {
	ToolGroups   *[]string
	Instructions string
	Thinking     kernel.ThinkingLevel
	Skills       []SkillName
}

// DefaultSpecName names the default configuration; it is never a preset.
const DefaultSpecName = "Default"

// DefaultSpec is the agent Spec the defaults give in a process whose
// registered groups are registered. An explicit list keeps only the groups
// available reports true for, so a group this process did not enable is
// dropped rather than refused. Every call returns fresh slices, never nil.
func DefaultSpec(d AgentDefaults, registered []string, available func(string) bool) Spec {
	s := Spec{
		Name: DefaultSpecName, Mode: ModeAgent, Instructions: d.Instructions, Thinking: d.Thinking,
		ToolGroups: []string{}, Skills: append([]SkillName{}, d.Skills...),
	}
	if d.ToolGroups == nil {
		s.ToolGroups = append(s.ToolGroups, registered...)
		return s
	}
	for _, g := range *d.ToolGroups {
		if available(g) && !slices.Contains(s.ToolGroups, g) {
			s.ToolGroups = append(s.ToolGroups, g)
		}
	}
	return s
}

// InlineSpec is a request's own agent config made whole: it is the run's
// entire Spec, so its empty lists, empty instructions and empty thinking
// stay as they are. Only a missing name or mode is filled, because neither
// is something a request chooses.
func InlineSpec(s Spec) Spec {
	s = s.clone()
	if s.Name == "" {
		s.Name = InlineSpecName
	}
	if s.Mode == "" {
		s.Mode = ModeAgent
	}
	return s
}

// InlineSpecName names a request's inline config.
const InlineSpecName = "Inline"

// InlineView is the base an inline Spec resolves against: no draft and no
// preset sit under it, so nothing falls back.
func InlineView(s Spec) PresetView {
	return PresetView{Ref: PresetRef{Kind: RefInline}, Spec: InlineSpec(s), ReadOnly: true}
}

// NamedInlineView is an inline Spec run as preset v: the run records v's
// ref and name, so its replies are v's, while every setting comes from s
// alone, nothing of v falling back into it. It is a saved agent the user
// edited on screen without saving.
func NamedInlineView(s Spec, v PresetView) PresetView {
	s.Name = v.Spec.Name
	iv := InlineView(s)
	iv.Ref = v.Ref
	return iv
}
