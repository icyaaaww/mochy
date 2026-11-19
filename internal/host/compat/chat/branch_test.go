package chat

import (
	"fmt"
	"net/http"
	"testing"

	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// regenerate, branchParentMessageId and branchFromRoot reach MP-20b's
// admission (old internal/service/chat.go:389-460): a regenerate reruns
// its session (or the threadId's last active branch) at the parent No or,
// without one, at the last user message, with no message; a parent forks
// a send below that No and fromRoot before the root, both in threadId's
// tree.
func TestChatBranchingDispatch(t *testing.T) {
	parent := int64(7)
	cases := []struct {
		name string
		body map[string]any
		want func(any) bool
	}{
		{"regenerate at parent", map[string]any{"threadId": "t1", "sessionId": "b1", "regenerate": true,
			"branchParentMessageId": parent, "messages": []any{userMessage("q")}}, func(v any) bool {
			in, ok := v.(runapp.RegenerateInput)
			return ok && in.Branch == "b1" && in.Tree == "t1" && in.AtNo == parent && in.Key == "r1"
		}},
		{"regenerate without anchor", map[string]any{"sessionId": "b1", "regenerate": true,
			"messages": []any{userMessage("q")}}, func(v any) bool {
			in, ok := v.(runapp.RegenerateInput)
			return ok && in.Branch == "b1" && in.Tree == "" && in.AtNo == 0
		}},
		{"regenerate by thread", map[string]any{"threadId": "t9", "regenerate": true,
			"messages": []any{userMessage("q")}}, func(v any) bool {
			in, ok := v.(runapp.RegenerateInput)
			return ok && in.Branch == "b9" && in.Tree == "t9"
		}},
		{"fork at parent", map[string]any{"threadId": "t1", "sessionId": "b1", "branchParentMessageId": parent,
			"messages": []any{userMessage("edit")}}, func(v any) bool {
			in, ok := v.(runapp.AdmitRunInput)
			return ok && in.Target == rundomain.ForkAtNo("t1", parent) && in.Message.Content == "edit" && in.ClientID == "c1"
		}},
		{"fork from root", map[string]any{"threadId": "t1", "sessionId": "b1", "branchFromRoot": true,
			"branchParentMessageId": parent, "messages": []any{userMessage("edit")}}, func(v any) bool {
			in, ok := v.(runapp.AdmitRunInput)
			return ok && in.Target == rundomain.ForkFromRoot("t1") && in.Message.Content == "edit"
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			w.last["t9"] = "b9"
			w.admitErr = rundomain.ErrSlotBusy
			c.body["runId"] = "r1"
			w.do(http.MethodPost, "/v1/chat", c.body)
			if len(w.admitted) != 1 || !c.want(w.admitted[0]) {
				t.Fatalf("admitted %#v", w.admitted)
			}
		})
	}
}

// The old refusals of a regenerate or a branch: each streams only its
// RUN_ERROR, and nothing is admitted for the ones decided here.
func TestChatBranchingRefusals(t *testing.T) {
	cases := []struct {
		name       string
		body       map[string]any
		err        error
		code, text string
	}{
		{"root regenerate", map[string]any{"sessionId": "b1", "regenerate": true, "branchFromRoot": true},
			nil, "internal_error", textInternal + "regenerate requires an existing branch"},
		{"regenerate without conversation", map[string]any{"regenerate": true}, nil, "internal_error",
			textInternal + "regenerate requires an existing branch"},
		{"no user message", map[string]any{"sessionId": "b1", "regenerate": true}, rundomain.ErrNoUserMessage,
			"internal_error", textInternal + "regenerate: no user message to continue from"},
		{"other tree", map[string]any{"threadId": "t2", "sessionId": "b1", "regenerate": true}, rundomain.ErrForbidden,
			"forbidden", "forbidden"},
		{"fork without thread", map[string]any{"sessionId": "b1", "branchParentMessageId": 3}, nil,
			"invalid_thread", "invalid thread"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			if c.err != nil {
				w.admitErr = fmt.Errorf("admit: %w", c.err)
			}
			c.body["messages"] = []any{userMessage("q")}
			rec := w.do(http.MethodPost, "/v1/chat", c.body)
			evs := events(t, rec)
			if len(evs) != 1 || evs[0].m["code"] != c.code || evs[0].m["message"] != c.text {
				t.Fatalf("%v, want RUN_ERROR %s %q", evs, c.code, c.text)
			}
			if c.err == nil && len(w.admitted) != 0 {
				t.Fatalf("admitted %#v", w.admitted)
			}
		})
	}
}

// A regenerate or a branching send while the process drains is 503, as
// the old server refused every request but a plain send.
func TestChatBranchingWhileDraining(t *testing.T) {
	for _, body := range []map[string]any{
		{"sessionId": "b1", "regenerate": true},
		{"threadId": "t1", "branchFromRoot": true},
	} {
		w := newWorld(t)
		w.draining = true
		body["messages"] = []any{userMessage("q")}
		if rec := w.do(http.MethodPost, "/v1/chat", body); rec.Code != http.StatusServiceUnavailable || len(w.admitted) != 0 {
			t.Fatalf("%v: %d %s", body, rec.Code, rec.Body.String())
		}
	}
}
