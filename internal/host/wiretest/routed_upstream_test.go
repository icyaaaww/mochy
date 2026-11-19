package wiretest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/host/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// route sends the chat requests whose messages satisfy match to up.
type route struct {
	match func(upCall) bool
	up    *fakeoai.Server
}

// routedUpstream is one upstream address in front of several scripted
// servers. A chat request goes to the first route it matches, so a reply is
// read by the run it was written for whatever order the runs ask in; any
// other request goes to the last route. It returns the base URL to
// configure.
func routedUpstream(t *testing.T, routes ...route) string {
	t.Helper()
	proxies := make([]*httputil.ReverseProxy, len(routes))
	for i, r := range routes {
		to, err := url.Parse(strings.TrimSuffix(r.up.URL(), "/v1"))
		if err != nil {
			t.Fatal(err)
		}
		proxies[i] = httputil.NewSingleHostReverseProxy(to)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		to := proxies[len(proxies)-1]
		var c upCall
		if strings.HasSuffix(r.URL.Path, "/chat/completions") && json.Unmarshal(body, &c) == nil {
			for i, rt := range routes {
				if rt.match(c) {
					to = proxies[i]
					break
				}
			}
		}
		to.ServeHTTP(w, r)
	}))
	// A request still held at the end of the test is cut, not waited for.
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	return srv.URL + "/v1"
}

// routedProc is a started server whose model is the routed upstream; fg is
// the foreground window of a delegation, zero for the default.
func routedProc(t *testing.T, db store.DB, fg time.Duration, routes ...route) *compatProc {
	t.Helper()
	p := newCompatProcWith(t, db, wire.Options{Deploy: upDeployAt(routedUpstream(t, routes...)), FgWindow: fg})
	p.start()
	return p
}

// fromSubagent matches a request of the sub-agent given task: only a
// sub-agent's own requests carry its hidden context note.
func fromSubagent(task string) func(upCall) bool {
	return func(c upCall) bool { return c.has("<subagent-context>") && c.has(task) }
}

func anyRequest(upCall) bool { return true }

// count is how often s occurs in c's messages.
func (c upCall) count(s string) int {
	n := 0
	for _, m := range c.Messages {
		n += strings.Count(fmt.Sprint(m.Content), s)
	}
	return n
}

// childEntry is a listed sub-agent branch.
type childEntry struct {
	Session   string          `json:"session_id"`
	Running   bool            `json:"running"`
	Origin    *subagentOrigin `json:"origin"`
	LatestRun *oldRun         `json:"latest_run"`
}

// children are the sub-agent branches listed for parent, by the tool call
// that started each.
func (p *compatProc) children(parent string) map[string]childEntry {
	p.t.Helper()
	var a struct {
		Activities map[string]struct {
			Branches []childEntry `json:"branches"`
		} `json:"activities"`
	}
	p.call(http.MethodGet, activityPath, nil, http.StatusOK, &a)
	out := map[string]childEntry{}
	for _, tree := range a.Activities {
		for _, b := range tree.Branches {
			if b.Origin != nil && b.Origin.ParentBranch == parent {
				out[b.Origin.ToolCall] = b
			}
		}
	}
	return out
}

// running is whether session is listed as running.
func (p *compatProc) running(session string) bool {
	p.t.Helper()
	var a oldActivities
	p.call(http.MethodGet, activityPath, nil, http.StatusOK, &a)
	for _, tree := range a.Activities {
		for _, b := range tree.Branches {
			if b.Session == session {
				return b.Running
			}
		}
	}
	p.t.Fatalf("session %s is not listed", session)
	return false
}

type pendingQuestion struct {
	ToolCallID string `json:"tool_call_id"`
	Status     string `json:"status"`
}

func (p *compatProc) pendingQuestions(session string) []pendingQuestion {
	p.t.Helper()
	var body struct {
		Questions []pendingQuestion `json:"questions"`
	}
	p.call(http.MethodGet, sessions+session+"/questions", nil, http.StatusOK, &body)
	return body.Questions
}

// askTwo are the old AskUserQuestion arguments: one single choice and one
// multiple choice.
const askTwo = `{"questions":[` +
	`{"question":"Which DB?","header":"Database","multiSelect":false,"options":[` +
	`{"label":"Postgres","description":"Relational, open source"},{"label":"MySQL","description":"Relational, widely hosted"}]},` +
	`{"question":"Which features?","header":"Features","multiSelect":true,"options":[` +
	`{"label":"Auth","description":"Sign-in and accounts"},{"label":"Billing","description":"Plans and invoices"}]}]}`

func askCall(id string) fakeoai.Reply {
	return fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: id, Name: "AskUserQuestion", Arguments: askTwo}}}
}
