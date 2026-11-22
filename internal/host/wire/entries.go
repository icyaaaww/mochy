package wire

import (
	"net/http"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	acthttp "github.com/mochyai/mochy/internal/activity/httpapi"
	actsse "github.com/mochyai/mochy/internal/activity/sse"
	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agenthttp "github.com/mochyai/mochy/internal/agent/httpapi"
	convhttp "github.com/mochyai/mochy/internal/conversation/httpapi"
	envapp "github.com/mochyai/mochy/internal/environment/app"
	envhttp "github.com/mochyai/mochy/internal/environment/httpapi"
	exechttp "github.com/mochyai/mochy/internal/execution/httpapi"
	"github.com/mochyai/mochy/internal/execution/sse"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxhttp "github.com/mochyai/mochy/internal/inbox/httpapi"
	modelhttp "github.com/mochyai/mochy/internal/model/httpapi"
	runhttp "github.com/mochyai/mochy/internal/run/httpapi"
	"github.com/mochyai/mochy/internal/store"
	toolshttp "github.com/mochyai/mochy/internal/tools/httpapi"
	usageapp "github.com/mochyai/mochy/internal/usage/app"
	usagehttp "github.com/mochyai/mochy/internal/usage/httpapi"
)

// entries builds every context's handler on the stack's use cases.
func (s *stack) entries() Entries {
	exec := http.NewServeMux()
	exechttp.Register(exec, s.Exec)
	events := http.NewServeMux()
	sse.Register(events, s.Exec)
	actEvents := http.NewServeMux()
	actsse.Register(actEvents, s.Feed)
	inbox := http.NewServeMux()
	inboxhttp.Register(inbox, inboxhttp.UseCases{
		Withdraw:  inboxapp.NewWithdrawItem(s.inboxTx),
		Queue:     inboxapp.NewListQueue(s.Inbox),
		Questions: s.Questions,
	})
	return Entries{
		Run:             runhttp.New(s.Admission, s.SendNow, s.Queries, s.stopByKey(), s.deleteBranch.Tx),
		Conversation:    convhttp.New(s.Conv, s.convTx),
		Execution:       exec,
		ExecutionEvents: events,
		Inbox:           inbox,
		Environment:     s.environmentEntry(),
		Agent:           s.agentEntry(),
		Model:           s.modelEntry(),
		Usage:           s.usageEntry(),
		Tools:           toolshttp.Handler(s.Tools),
		Activity:        acthttp.Handler(s.activityUseCases()),
		ActivityEvents:  actEvents,
	}
}

func (s *stack) environmentEntry() http.Handler {
	machines := s.Machine.Service
	return envhttp.Handler(envhttp.UseCases{
		GetBranchEnv: envapp.NewGetBranchEnv(s.Env),
		SetFocus:     envapp.NewSetFocus(s.Env),
		MountMachine: envapp.NewMountMachine(s.Env, machines, s.Clock),
		DetachMount:  envapp.NewDetachMount(s.Env),
		NotFound:     store.ErrNotFound,
	})
}

func (s *stack) agentEntry() http.Handler {
	models, groups := s.Model.Models, s.Tools
	a, opts := s.Agents, s.AgentCfg.opts
	return agenthttp.Handler(agenthttp.UseCases{
		ListAgents:   agentapp.NewListAgents(a, opts...),
		GetAgent:     agentapp.NewGetAgent(a, opts...),
		CreatePreset: agentapp.NewCreatePreset(a, models, groups, s.AgentCfg.Global, s.AgentCfg.User),
		UpdatePreset: agentapp.NewUpdatePreset(a, models, groups, s.AgentCfg.Global, s.AgentCfg.User),
		DeletePreset: agentapp.NewDeletePreset(a),
		GetDraft:     agentapp.NewGetDraft(s.DB, a.Bind),
		EditDraft:    agentapp.NewEditDraft(a, s.Conv, s.DB, a.Bind, groups, s.AgentCfg.Global, s.AgentCfg.User, opts...),
		DiscardDraft: agentapp.NewDiscardDraft(s.DB, a.Bind),
		PromoteDraft: agentapp.NewPromoteDraft(s.DB, a.Bind, a, a),
		SaveDraftAs:  agentapp.NewSaveDraftAs(s.DB, a.Bind, a),
		ListSkills:   agentapp.NewListSkills(s.AgentCfg.Global, s.AgentCfg.User),
	})
}

func (s *stack) modelEntry() http.Handler {
	m := s.Model
	return modelhttp.Handler(modelhttp.Services{
		Channels: m.ChannelOps,
		Catalog:  m.Models,
		Router:   m.Router,
		Remote:   m.Probe,
		Keyring:  m.Keyring,
		Settings: m.Settings,
	})
}

func (s *stack) usageEntry() http.Handler {
	v := s.Model.Usage
	return usagehttp.Handler(usagehttp.UseCases{
		OwnerStats:        usageapp.NewOwnerStats(v),
		ConversationUsage: usageapp.NewConversationUsage(v),
		RunUsage:          usageapp.NewRunUsage(v),
		SiteStats:         usageapp.NewSiteStats(v),
		ListRequests:      usageapp.NewListRequests(v),
	})
}

// activityUseCases are the activity use cases the native and the old routes call.
func (s *stack) activityUseCases() acthttp.UseCases {
	a := s.Activity
	return acthttp.UseCases{GetList: actapp.NewGetList(a), Search: actapp.NewSearch(a),
		MarkRead: actapp.NewMarkRead(s.DB, a.Bind), MarkUnread: actapp.NewMarkUnread(s.DB, a.Bind), AckRuns: actapp.NewAckRuns(s.DB, a.Bind)}
}
