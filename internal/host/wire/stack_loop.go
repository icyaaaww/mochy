package wire

import (
	"context"
	"net"
	"net/url"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	agentapp "github.com/mochyai/mochy/internal/agent/app"
	envapp "github.com/mochyai/mochy/internal/environment/app"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/host/netguard"
	inboxtool "github.com/mochyai/mochy/internal/inbox/tool"
	"github.com/mochyai/mochy/internal/inject"
	memorytool "github.com/mochyai/mochy/internal/memory/tool"
	monitortool "github.com/mochyai/mochy/internal/monitor/tool"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/run/delegatetool"
	loopdomain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/toolrt"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
	"github.com/mochyai/mochy/internal/tools/web/httpfetch"
	"github.com/mochyai/mochy/internal/tools/web/modelsearch"
	usageapp "github.com/mochyai/mochy/internal/usage/app"
	"golang.org/x/net/http/httpproxy"
)

// buildTools registers the general tools over the cloud files and the
// execution service (the shell tools' sessions and reads), the cloud and
// object tools over the cloud space, the web tools on the search settings
// (opt.Web as the deployment default, the direct fetcher behind the dial
// guard last), the inbox ask tool, the environment tools and the monitor
// tools, whose stopper TaskStop also reaches.
func (s *stack) buildTools(ctx context.Context, plan hostdomain.DeploymentPlan, opt Options, env toolsapp.EnvDeps) error {
	allow := opt.WebAllowPrivate || plan.Cfg.WebFetchAllowPrivate
	direct, err := httpfetch.New(httpfetch.Config{Dial: envDialer(netguard.Policy{AllowPrivate: allow}),
		MaxRedirects: toolsdomain.FetchRedirects, Timeout: toolsdomain.FetchTimeout})
	if err != nil {
		return err
	}
	s.Web, err = toolsapp.NewWeb(toolsapp.WebDeps{Repo: s.web, Models: s.Model.Models,
		Model: modelsearch.Provider{Router: s.Model.Router}, Hosted: hostedForUsers(),
		Default: opt.Web, Direct: direct})
	if err != nil {
		return err
	}
	bg := execapp.NewToolExecs(s.Exec)
	var cloudSpace toolsapp.CloudSpace
	if !opt.DisableCloudSpace {
		cloudSpace = s.Files.Space
	}
	tools := toolsapp.GeneralTools(toolsapp.GeneralDeps{Images: s.Files.Keys, CloudSpace: cloudSpace, Conversation: s.Conv,
		Sessions: bg, Reads: bg, Worlds: s.Worlds, Clock: s.Clock, TaskStopper: monitortool.Stopper{Svc: s.Monitor}})
	if !opt.DisableCloudSpace {
		tools = append(tools, toolsapp.CloudTools(toolsapp.CloudDeps{
			Space:        s.Files.Space,
			Images:       s.Files.Keys,
			Conversation: s.Conv,
			Clock:        s.Clock,
			MaxFileSize:  plan.Cfg.MaxFileSize,
		})...)
	}
	tools = append(tools, toolsapp.NewWebTools(s.Web)...)
	reads := runapp.SessionReads{DB: s.DB, Exec: s.Exec, Inbox: s.InboxSvc, Activity: actapp.NewGetSessions(s.Activity.SessionEntries), Conversation: s.Conv}
	tools = append(tools, delegatetool.ListSessions{Reads: reads}, delegatetool.ReadSession{Reads: reads}, inboxtool.AskUser{Policy: askPolicy(plan.Timings())}, s.AgentCfg.skillTool(),
		delegatetool.New(runapp.NewDelegations(s.Runs, s.Conv)), delegatetool.SendMessage{})
	tools = append(tools, toolsapp.EnvTools(env)...)
	tools = append(tools, toolsapp.ImageTools(toolsapp.ImageDeps{
		Images:       s.Files.Keys,
		CloudSpace:   cloudSpace,
		Conversation: s.Conv,
		Models:       s.Model.Models,
		Runner:       s.Model.Router,
		Clock:        s.Clock,
	})...)
	tools = append(tools, monitortool.Tools(s.Monitor)...)
	if s.Memory != nil {
		tools = append(tools, memorytool.MaintenanceTools(s.Memory)...)
	}
	s.Tools, err = toolsapp.RegisterTools(ctx, toolsapp.Deps{Clock: s.Clock, Worlds: s.Worlds, YieldAfter: toolsdomain.ExecYieldDefault}, tools)
	return err
}

// buildDriver is run's loop Driver on the lower services and its writes
// on tx's stores. The tool catalog checks for file changes before each model call.
func (s *stack) buildDriver(tx runapp.Stores, world *envapp.ResolveWorld) *loopapp.Driver {
	var cloudSpace loopapp.CloudSpace
	if !s.disableCloudSpace {
		cloudSpace = s.Files.Space
	}
	p := loopapp.Ports{
		History:     s.Conv,
		Inputs:      s.InboxSvc,
		Settlements: loopapp.Settlements{Inbox: s.InboxSvc, Exec: s.Exec},
		Tools:       s.Tools,
		Worlds:      world,
		Execs:       execapp.NewToolExecs(s.Exec),
		Models:      s.Model.Router,
		Attachments: s.Files.Keys,
		Files:       s.Tools,
		DB:          s.DB,
		Catalog:     agentapp.NewLiveCatalog(s.Agents, s.AgentCfg.Global, s.AgentCfg.User),
		CloudSpace:  cloudSpace,
		Usage:       usageapp.NewRunUsage(s.Model.Usage),
	}
	opts := loopapp.Options{
		Registry:          s.Registry,
		Clock:             s.Clock,
		Batches:           s.Batches,
		EpochContributors: s.epochContributors(),
		MaintenanceWorld:  s.maintenanceWorld,
		HostScope:         s.memoryDir,
	}
	if s.Memory != nil {
		opts.PathPolicy = s.Memory
		opts.RebakePolicy = loopdomain.ScopeRebakePolicy
	}
	return loopapp.NewDriver(p, tx.Loop(), s.contributors(), toolrt.Exec(s.Tools.Execute), opts)
}

// contributors are the todo reminder and (when memory is on) optional vector pre-recall.
func (s *stack) contributors() []inject.Contributor {
	out := []inject.Contributor{toolsapp.NewTodoReminder()}
	if s.Memory != nil {
		out = append(out, s.Memory)
	}
	return out
}

// epochContributors are memory's static epoch fragments where memory is on.
func (s *stack) epochContributors() []inject.EpochContributor {
	if s.Memory == nil {
		return nil
	}
	return []inject.EpochContributor{s.Memory}
}

// envDialer freezes the environment at assembly and applies NO_PROXY to
// each target before sending it through the IP guard. HTTP_PROXY remains
// the fallback for WebFetch, which upgrades initial URLs to HTTPS.
func envDialer(policy netguard.Policy) func(context.Context, string, string) (net.Conn, error) {
	cfg := httpproxy.FromEnvironment()
	if cfg.HTTPSProxy == "" {
		cfg.HTTPSProxy = cfg.HTTPProxy
	}
	proxy := cfg.ProxyFunc()
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		u, err := proxy(&url.URL{Scheme: "https", Host: addr})
		if err != nil {
			return nil, err
		}
		return netguard.Dialer(policy, u)(ctx, network, addr)
	}
}
