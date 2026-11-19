package wire

import (
	"context"
	"net"
	"net/url"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	envapp "github.com/mochyai/mochy/internal/environment/app"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/host/netguard"
	inboxtool "github.com/mochyai/mochy/internal/inbox/tool"
	"github.com/mochyai/mochy/internal/inject"
	memorytool "github.com/mochyai/mochy/internal/memory/tool"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/run/delegatetool"
	"github.com/mochyai/mochy/internal/toolrt"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
	"github.com/mochyai/mochy/internal/tools/web/httpfetch"
	"golang.org/x/net/http/httpproxy"
)

// buildTools registers the general tools over the cloud files and the
// execution service (the shell tools' sessions and reads), the cloud and
// object tools over the cloud space, WebFetch on opt's hosted fetcher or
// else the direct one behind the dial guard, WebSearch when opt names a
// search backend, the inbox ask tool and the environment tools.
func (s *stack) buildTools(ctx context.Context, plan hostdomain.DeploymentPlan, opt Options, env toolsapp.EnvDeps) error {
	fetch := opt.Fetch
	if fetch == nil {
		allow := opt.WebAllowPrivate || plan.Cfg.WebFetchAllowPrivate
		direct, err := httpfetch.New(httpfetch.Config{Dial: envDialer(netguard.Policy{AllowPrivate: allow}),
			MaxRedirects: toolsdomain.FetchRedirects, Timeout: toolsdomain.FetchTimeout})
		if err != nil {
			return err
		}
		fetch = direct
	}
	bg := execapp.NewToolExecs(s.Exec)
	tools := toolsapp.GeneralTools(toolsapp.GeneralDeps{Files: s.Files.Keys, Sessions: bg, Reads: bg, Worlds: s.Worlds, Clock: s.Clock})
	tools = append(tools, toolsapp.CloudTools(toolsapp.CloudDeps{Space: s.Files.Space, Clock: s.Clock, MaxFileSize: plan.Cfg.MaxFileSize})...)
	tools = append(tools, toolsapp.NewWebTools(opt.Search, fetch, s.Clock.Now())...)
	reads := runapp.SessionReads{DB: s.DB, Exec: s.Exec, Inbox: s.InboxSvc, Activity: actapp.NewGetSessions(s.Activity.SessionEntries), Conversation: s.Conv}
	tools = append(tools, delegatetool.ListSessions{Reads: reads}, delegatetool.ReadSession{Reads: reads}, inboxtool.AskUser{Policy: askPolicy(plan.Timings())}, s.AgentCfg.skillTool(),
		delegatetool.New(runapp.NewDelegations(s.Runs, s.Conv)), delegatetool.SendMessage{})
	tools = append(tools, toolsapp.EnvTools(env)...)
	if s.Memory != nil && s.Memory.Config().DedicatedTools {
		tools = append(tools, memorytool.RunTools(s.Memory)...)
	}
	var err error
	s.Tools, err = toolsapp.RegisterTools(ctx, toolsapp.Deps{Clock: s.Clock, Worlds: s.Worlds, YieldAfter: toolsdomain.ExecYieldDefault}, tools)
	return err
}

// buildDriver is run's loop Driver on the lower services and its writes
// on tx's stores, with the todo reminder as its only contributor. The tool
// catalog checks for file changes before each model call.
func (s *stack) buildDriver(tx runapp.Stores, world *envapp.ResolveWorld) *loopapp.Driver {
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
	}
	return loopapp.NewDriver(p, tx.Loop(), s.contributors(), toolrt.Exec(s.Tools.Execute),
		loopapp.Options{Registry: s.Registry, Clock: s.Clock, Batches: s.Batches, Instructors: s.instructors()})
}

// contributors is the todo reminder alone, gated on the run's tools.
func (s *stack) contributors() []inject.Contributor {
	r := toolsapp.NewTodoReminder()
	return []inject.Contributor{r}
}

// instructors are memory's context where memory is on.
func (s *stack) instructors() []inject.Instructor {
	if s.Memory == nil {
		return nil
	}
	return []inject.Instructor{s.Memory}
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
