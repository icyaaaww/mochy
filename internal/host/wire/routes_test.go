package wire

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mochyai/mochy/internal/host/app"
	"github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/host/httpapi"
	"github.com/mochyai/mochy/internal/identity"
)

type noIdentity struct{}

func (noIdentity) Authenticate(context.Context, *http.Request) (identity.External, error) {
	return identity.External{}, identity.ErrRejected
}
func (noIdentity) ID() string           { return "local" }
func (noIdentity) Routes() http.Handler { return nil }

// owner answers with its name, so a request shows who served it.
func owner(name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Owner", name) })
}

// tag marks a request with the middleware it went through.
func tag(name string) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Middleware", name)
			h.ServeHTTP(w, r)
		})
	}
}

func entries() Entries {
	return Entries{Run: owner("run"), Conversation: owner("conversation"), Execution: owner("execution"),
		ExecutionEvents: owner("events"), Inbox: owner("inbox"), Environment: owner("environment"),
		Agent: owner("agent"), Model: owner("model"), Usage: owner("usage"), Tools: owner("tools"),
		Activity: owner("activity"), ActivityEvents: owner("activity-events")}
}

// TestRouteTable sends the requests of the native key paths (S1 send and
// stream, S4/S12 reconnect, S6 fork, S10 mount and approval, S15 history)
// through host/httpapi and checks the owner and the middleware.
func TestRouteTable(t *testing.T) {
	h := httpapi.New(httpapi.Config{Ready: func() app.Readiness { return app.Readiness{Ready: true} },
		Caps: func() domain.Capabilities { return domain.Capabilities{} }, Identity: noIdentity{},
		Rest: tag("rest"), Stream: tag("stream"), Mounts: entries().Mounts()})
	for _, c := range []struct {
		method, path, owner, mw string
	}{
		{"POST", "/trees", "run", "rest"},
		{"POST", "/branches/b1/messages", "run", "rest"},
		{"POST", "/branches/b1/send-now", "run", "rest"},
		{"POST", "/branches/b1/continue", "run", "rest"},
		{"POST", "/branches/b1/regenerate", "run", "rest"},
		{"POST", "/trees/t1/fork", "run", "rest"},
		{"GET", "/runs/active", "run", "rest"},
		{"GET", "/runs/r1", "run", "rest"},
		{"GET", "/v1/executions/x1/events", "events", "stream"},
		{"GET", "/v1/executions/x1", "execution", "rest"},
		{"POST", "/v1/executions/x1/cancel", "execution", "rest"},
		{"GET", "/branches/b1/history", "conversation", "rest"},
		{"GET", "/trees/t1/map", "conversation", "rest"},
		{"DELETE", "/branches/b1", "run", "rest"},
		{"GET", "/runs/r1/questions", "inbox", "rest"},
		{"POST", "/questions/q1/answer", "inbox", "rest"},
		{"POST", "/questions/q1/presence", "inbox", "rest"},
		{"GET", "/branches/b1/inbox", "inbox", "rest"},
		{"POST", "/branches/b1/environment/mounts", "environment", "rest"},
		{"PUT", "/branches/b1/environment/focus", "environment", "rest"},
		{"GET", "/agents", "agent", "rest"},
		{"PUT", "/trees/t1/agent-draft", "agent", "rest"},
		{"POST", "/trees/t1/agent-draft/promote", "agent", "rest"},
		{"POST", "/channels", "model", "rest"},
		{"GET", "/routing-policy", "model", "rest"},
		{"PUT", "/routing-policy", "model", "rest"},
		{"PUT", "/admin/failover-policy", "model", "rest"},
		{"GET", "/models/m1/capabilities", "model", "rest"},
		{"GET", "/api/usage/runs/r1", "usage", "rest"},
		{"GET", "/api/usage/site", "usage", "rest"},
		{"GET", "/tools", "tools", "rest"},
		{"GET", "/activity/list", "activity", "rest"},
		{"POST", "/activity/branches/b1/read", "activity", "rest"},
		{"POST", "/activity/trees/t1/ack", "activity", "rest"},
		{"GET", "/activity/stream", "activity-events", "stream"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if got := rec.Header().Get("Owner"); got != c.owner || rec.Header().Get("Middleware") != c.mw {
			t.Errorf("%s %s: owner %q via %q (code %d), want %q via %q", c.method, c.path, got,
				rec.Header().Get("Middleware"), rec.Code, c.owner, c.mw)
		}
	}
}

func TestMountsSkipsAbsentOwners(t *testing.T) {
	for _, m := range (Entries{Run: owner("run")}).Mounts() {
		if m.Handler == nil {
			t.Fatalf("%s mounted with a nil handler", m.Pattern)
		}
	}
	if n := len((Entries{}).Mounts()); n != 0 {
		t.Fatalf("empty entries mount %d routes", n)
	}
}
