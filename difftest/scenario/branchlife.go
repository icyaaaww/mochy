package scenario

import (
	"net/http"

	"github.com/mochyai/difftest/fakeup"
)

// BranchLife is S18: one tree through the twelve steps of a conversation's
// life: send, reply, edit the root, regenerate, fork, pin, mark unread, open
// and read, delete the middle branch, delete down to one branch, delete the
// last (the tree leaves the list), import a new tree. Two devices follow the
// activity feed from the start. After every step the list read waits for the
// field the step changes, and for both devices to show the list it returned:
// that list is the record, so a device that misses an update fails the step
// instead of passing on a lucky timing.
func BranchLife() Scenario {
	list := "/v1/sessions/activity"
	devices := []string{"dev1", "dev2"}
	settle := func(name, field string, want any) Poll {
		return Poll{Name: name, Proc: "A", Path: list, Field: field, Want: want, Timeout: 30 * sec, Feeds: devices}
	}
	unlisted := func(name, field string) Poll {
		return Poll{Name: name, Proc: "A", Path: list, Field: field, Absent: true, Timeout: 30 * sec, Feeds: devices}
	}
	session := func(id string) string { return "/v1/sessions/{{" + id + "}}" }
	question := "Plan the launch " + fakeup.Marker("life")
	imported := "activities.{{imported}}.branches[session_id={{importedSession}}].title"
	return Scenario{
		Name: "s18-branch-life",
		Assets: []string{"CONV-C2-1", "conversation-activity.md (incremental synchronization, lines)",
			"code:conversation#12", "code:conversation#15", "code:conversation#16", "code:conversation#44", "code:conversation#63"},
		Upstream: map[string][]fakeup.Reply{
			// One reply per run, none spare: a model call the script did not
			// plan is a lane that ran out.
			"life": {{Text: "first reply", Gate: "g18"}, text("edited reply"), text("regenerated reply"), text("forked reply")},
		},
		Steps: []Step{
			StartServer{Proc: "A"},
			Follow{Feed: "dev1", Proc: "A", Timeout: 30 * sec},
			Follow{Feed: "dev2", Proc: "A", Timeout: 30 * sec},
			get("empty list", "A", list),
			// 1 send: the run is open and its model call held.
			OpenSSE{Stream: "send", Proc: "A", Path: "/v1/chat", Body: plainChat("run-s18-send", question)},
			WaitFor{Stream: "send", Type: "RUN_STARTED", Timeout: 20 * sec,
				Save: map[string]string{"session": "sessionId", "thread": "threadId"}},
			WaitGate{Gate: "g18", Timeout: 20 * sec},
			settle("send", activityOf("session", "running"), true),
			// 2 reply
			ReleaseGate{Gate: "g18"},
			WaitStreamEnd{Stream: "send", Timeout: 30 * sec},
			settle("reply", activityOf("session", "latest_run.status"), "succeeded"),
			HTTP{Name: "history", Proc: "A", Method: http.MethodGet, Path: session("session"),
				Save: map[string]string{"user": "messages.0.id", "reply": "messages.1.id"}},
			// 3 edit the root: a second root in the same tree
			OpenSSE{Stream: "edit", Proc: "A", Path: "/v1/chat", Body: map[string]any{
				"threadId": "{{thread}}", "sessionId": "{{session}}", "runId": "run-s18-edit", "branchFromRoot": true,
				"messages":       []any{userMessage("Plan a smaller launch " + fakeup.Marker("life"))},
				"forwardedProps": map[string]any{"model": Model, "mode": "chat"}}},
			WaitFor{Stream: "edit", Type: "RUN_STARTED", Timeout: 20 * sec,
				Save: map[string]string{"edited": "sessionId", "editedRun": "runId"}},
			WaitStreamEnd{Stream: "edit", Timeout: 30 * sec},
			settle("edit root", activityOf("edited", "latest_run.status"), "succeeded"),
			// 4 regenerate the first reply: a second reply to the first message
			OpenSSE{Stream: "regen", Proc: "A", Path: "/v1/chat", Body: regenerateChat("run-s18-regen", "{{thread}}", question)},
			WaitFor{Stream: "regen", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"regen": "sessionId"}},
			WaitStreamEnd{Stream: "regen", Timeout: 30 * sec},
			settle("regenerate", activityOf("regen", "latest_run.status"), "succeeded"),
			// 5 fork: a new message after the first reply, which the first
			// branch's tail now has a branch growing from
			OpenSSE{Stream: "fork", Proc: "A", Path: "/v1/chat", Body: branchChat("run-s18-fork", "and the budget "+fakeup.Marker("life"), "reply")},
			WaitFor{Stream: "fork", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"fork": "sessionId"}},
			WaitStreamEnd{Stream: "fork", Timeout: 30 * sec},
			settle("fork", activityOf("fork", "latest_run.status"), "succeeded"),
			// 6 pin a branch that is deleted later
			HTTP{Name: "pin", Proc: "A", Method: http.MethodPatch, Path: session("regen"), Body: map[string]any{"pinned": true}},
			settle("pinned", activityOf("regen", "pinned"), true),
			// 7 mark unread
			HTTP{Name: "mark unread", Proc: "A", Method: http.MethodPut, Path: session("edited") + "/read", Body: map[string]any{"read": false}},
			settle("marked unread", activityOf("edited", "marked_unread"), true),
			// 8 open it: the finished run is acknowledged, then the mark is
			// cleared (the mark alone keeps the branch unread)
			HTTP{Name: "read runs", Proc: "A", Method: http.MethodPost, Path: session("edited") + "/read",
				Body: map[string]any{"run_ids": []any{"{{editedRun}}"}}},
			unlisted("run acknowledged", activityOf("edited", "unread_runs.0.run_id")),
			HTTP{Name: "mark read", Proc: "A", Method: http.MethodPut, Path: session("edited") + "/read", Body: map[string]any{"read": true}},
			settle("opened", activityOf("edited", "has_unread"), false),
			// 9 delete the middle branch (the pinned one)
			HTTP{Name: "delete middle", Proc: "A", Method: http.MethodDelete, Path: session("regen")},
			unlisted("middle gone", activityOf("regen", "session_id")),
			// 10 delete down to one branch
			HTTP{Name: "delete second", Proc: "A", Method: http.MethodDelete, Path: session("edited")},
			unlisted("one left", activityOf("edited", "session_id")),
			// 11 delete the last: the tree leaves the list
			HTTP{Name: "delete last", Proc: "A", Method: http.MethodDelete, Path: session("fork")},
			unlisted("tree gone", "activities.{{thread}}"),
			// 12 import a new tree
			HTTP{Name: "import", Proc: "A", Method: http.MethodPost, Path: "/v1/conversation-imports",
				Body: map[string]any{"source": "difftest", "conversations": []any{map[string]any{
					"idempotency_key": "s18-import", "title": "Imported launch plan",
					"messages": []any{
						map[string]any{"role": "user", "content": "How do we launch?"},
						map[string]any{"role": "assistant", "content": "In three steps.", "model": Model},
					}}}},
				Save: map[string]string{"imported": "results.0.tree_id", "importedSession": "results.0.session_id"}},
			settle("imported", imported, "Imported launch plan"),
		},
	}
}
