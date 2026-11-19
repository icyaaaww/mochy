// Package chat is the old frontend's chat entry over the native run and
// execution use cases: POST /v1/chat admits and streams in one response,
// GET /v1/sessions/{id}/events resumes a branch's run, the two cancel
// routes stop by branch or by the client's runId, and GET
// /v1/sessions/active lists the running runs.
package chat

import (
	"context"
	"iter"
	"log/slog"
	"net/http"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// The use cases the routes call, declared here with only the methods used.
type (
	admitter interface {
		Send(ctx context.Context, p kernel.Principal, in runapp.SendInput) (runapp.AdmitOutput, error)
		AdmitRun(ctx context.Context, p kernel.Principal, in runapp.AdmitRunInput) (runapp.AdmitOutput, error)
		ContinueWith(ctx context.Context, p kernel.Principal, in runapp.ContinueInput) (runapp.AdmitOutput, error)
		Regenerate(ctx context.Context, p kernel.Principal, in runapp.RegenerateInput) (runapp.AdmitOutput, error)
	}
	executions interface {
		Follow(ctx context.Context, p kernel.Principal, id kernel.ExecID, cur kernel.Cursor) iter.Seq2[execapp.FollowItem, error]
		Head(ctx context.Context, p kernel.Principal, id kernel.ExecID) (execdomain.StreamHead, error)
		ForegroundCalls(ctx context.Context, p kernel.Principal, parent kernel.ExecID, tools []string) iter.Seq2[[]execapp.Delegation, error]
		Cancel(ctx context.Context, c execapp.CancelCmd) (execapp.CancelResult, error)
	}
	keyStopper interface {
		Do(ctx context.Context, p kernel.Principal, key rundomain.AdmitKey) error
	}
	queue interface {
		Do(ctx context.Context, p kernel.Principal, b kernel.BranchID) ([]inboxdomain.Item, error)
	}
	models interface {
		List(ctx context.Context, owner kernel.OwnerID) ([]modelapp.ModelEntry, error)
	}
	// routes is model's Router: where a continue starts, and a run's
	// switch-now.
	routes interface {
		Continue(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID, admit string, switchChannel bool, target string) error
		SwitchNow(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID, model modeldomain.ModelID, from, to string) error
	}
)

type deps struct {
	admit    admitter
	exec     executions
	stop     keyStopper
	queue    queue
	models   models
	routes   routes
	branches kit.Branches
	runs     kit.Runs
	streams  kit.Streams
	agents   kit.Agents
	images   imageStore
	draining func() bool
	log      *slog.Logger
}

// Register mounts the old chat routes on mux over s.
func Register(mux *http.ServeMux, s kit.Services) {
	d := &deps{admit: s.Admission, exec: s.Exec, stop: s.StopByKey, queue: s.Inbox.Queue, models: s.Models,
		routes: s.Router, branches: s.Branches, runs: s.Runs, streams: s.Streams, agents: s.Agents, images: s.Files, draining: s.Draining,
		log: s.Log()}
	d.register(mux)
}

func (d *deps) register(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/chat", d.chat)
	mux.HandleFunc("GET /v1/sessions/active", d.active)
	mux.HandleFunc("GET /v1/sessions/{id}/events", d.events)
	mux.HandleFunc("POST /v1/sessions/{id}/cancel", d.cancelSession)
	mux.HandleFunc("POST /v1/sessions/{id}/switch-channel", d.switchChannel)
	mux.HandleFunc("POST /v1/runs/{id}/cancel", d.cancelRun)
}

// principal is the caller; host/httpapi authenticates every /api request,
// so a request without one is refused.
func principal(w http.ResponseWriter, r *http.Request) (kernel.Principal, bool) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		kit.JSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
	}
	return p, ok
}

// errorBody is the old {"error"} body without a code.
func errorBody(w http.ResponseWriter, status int, msg string) {
	kit.JSON(w, status, map[string]string{"error": msg})
}
