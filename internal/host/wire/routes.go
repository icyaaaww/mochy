package wire

import (
	"net/http"

	"github.com/mochyai/mochy/internal/host/httpapi"
)

// Entries are the context handlers host mounts. Each serves its own
// patterns; several share a path prefix (/branches/, /trees/, /runs/), so
// every pattern is mounted exactly as its owner registers it.
type Entries struct {
	Run          http.Handler
	Conversation http.Handler
	Execution    http.Handler
	// ExecutionEvents is execution/sse: the stream middleware applies.
	ExecutionEvents http.Handler
	Inbox           http.Handler
	Environment     http.Handler
	Agent           http.Handler
	Model           http.Handler
	Usage           http.Handler
	Tools           http.Handler
	Activity        http.Handler
	// ActivityEvents is activity/sse: the stream middleware applies.
	ActivityEvents http.Handler
}

// route is one owner's pattern list.
type route struct {
	h        http.Handler
	stream   bool
	patterns []string
}

func (e Entries) routes() []route {
	return []route{
		{e.Run, false, []string{"POST /branches/{id}/messages", "POST /branches/{id}/send-now",
			"POST /branches/{id}/continue", "POST /branches/{id}/regenerate", "POST /trees", "POST /trees/{id}/fork",
			"GET /runs/active", "GET /runs/{id}", "POST /v1/runs/stop", "DELETE /branches/{id}"}},
		{e.Conversation, false, []string{"GET /trees/{id}/map", "GET /branches/{id}/history",
			"PATCH /branches/{id}"}},
		{e.Execution, false, []string{"GET /v1/executions/{id}", "GET /v1/executions/{id}/lineage",
			"POST /v1/executions/{id}/cancel"}},
		{e.ExecutionEvents, true, []string{"GET /v1/executions/{id}/events"}},
		{e.Inbox, false, []string{"DELETE /inbox/{item}", "GET /branches/{id}/inbox",
			"GET /runs/{id}/questions", "POST /questions/{id}/answer", "POST /questions/{id}/presence"}},
		{e.Environment, false, []string{"GET /branches/{id}/environment",
			"PUT /branches/{id}/environment/focus", "POST /branches/{id}/environment/mounts",
			"DELETE /branches/{id}/environment/mounts/{machine}"}},
		{e.Agent, false, []string{"/agents", "/agents/{id}", "/trees/{id}/agent-draft",
			"/trees/{id}/agent-draft/{action}", "GET /skills"}},
		{e.Model, false, []string{"/channels", "/channels/", "/routing-policy", "/catalog", "/catalog/",
			"/models", "/models/", "/admin/"}},
		{e.Usage, false, []string{"/api/usage/"}},
		{e.Tools, false, []string{"GET /tools"}},
		{e.Activity, false, []string{"GET /activity/list", "GET /activity/search",
			"POST /activity/branches/{id}/read", "POST /activity/branches/{id}/unread", "POST /activity/trees/{id}/ack"}},
		{e.ActivityEvents, true, []string{"GET /activity/stream"}},
	}
}

// Mounts is the route table handed to host/httpapi; owners left nil are
// not mounted.
func (e Entries) Mounts() []httpapi.Mount {
	var out []httpapi.Mount
	for _, r := range e.routes() {
		if r.h == nil {
			continue
		}
		for _, p := range r.patterns {
			out = append(out, httpapi.Mount{Pattern: p, Handler: r.h, Stream: r.stream})
		}
	}
	return out
}
