package wire

import (
	"errors"
	"log/slog"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	"github.com/mochyai/mochy/internal/agent/data/skilldir"
	userskills "github.com/mochyai/mochy/internal/agent/data/userskills"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/agent/skilltool"
	inboxtool "github.com/mochyai/mochy/internal/inbox/tool"
	"github.com/mochyai/mochy/internal/toolrt"
)

// agentStack is what every agent use case is built with: the global skill
// directories, the user skills and the deployment-wide options.
type agentStack struct {
	Global *skilldir.Dir
	User   *userskills.Skills
	deploy *DeployConfig
	opts   []agentapp.Option
}

// ClientGroups are the groups of tools every run has (AskUserQuestion's),
// which the old routes do not list as a switch.
var ClientGroups = []string{inboxtool.Group}

// openSkills scans the global skill directories; a skill that did not load,
// broke a soft rule or replaced another is an operator warning, not a
// startup failure.
func openSkills(dirs string) *skilldir.Dir {
	d := skilldir.Open(dirs)
	for _, p := range d.Problems() {
		msg := "wire: skill not loaded"
		if errors.Is(p.Err, agentdomain.ErrSkillWarning) {
			msg = "wire: skill warning"
		}
		slog.Warn(msg, "skill", p.Name, "source", p.Source, "err", p.Err)
	}
	return d
}

// skillTool is activate_skill over the stack's skill sources.
func (a *agentStack) skillTool() toolrt.Tool {
	return skilltool.New(agentapp.NewActivateSkill(a.Global, a.User))
}

// options are the agent options once the tool catalog exists: the
// deployment's agent defaults over the registered groups and the default
// model.
func (s *stack) agentOptions() []agentapp.Option {
	var d agentdomain.AgentDefaults
	if s.AgentCfg.deploy != nil {
		d = s.AgentCfg.deploy.Agent.defaults()
	}
	opts := []agentapp.Option{
		agentapp.WithAgentDefaults(d, s.Tools.Groups(), s.Tools),
	}
	if s.Model.Defaults != nil {
		opts = append(opts, agentapp.WithDefaultModel(s.Model.Defaults))
	}
	return opts
}
