//go:build darwin || linux

package app_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/inject"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/tools/app"
	"github.com/mochyai/mochy/internal/tools/domain"
)

const runTestsArgs = `{"todos":[{"content":"Run tests","activeForm":"Running tests","status":"in_progress"}]}`

func textNode(role wire.Role, s string) wire.Node {
	return wire.Node{Role: role, Parts: wire.Parts{wire.Text{Text: s}}}
}

func turns(n int) []wire.Node {
	out := make([]wire.Node, n)
	for i := range out {
		out[i] = textNode(wire.RoleAssistant, fmt.Sprint("turn ", i))
	}
	return out
}

func writeCall(id, args string) wire.Node {
	return wire.Node{Role: wire.RoleAssistant, Parts: wire.Parts{wire.ToolCall{CallID: id, Name: domain.ToolTodoWrite, Args: args}}}
}

func resultNode(id, content string, failed bool) wire.Node {
	status := wire.ToolOK
	if failed {
		status = wire.ToolError
	}
	return wire.Node{Role: wire.RoleTool, Parts: wire.Parts{wire.ToolResult{CallID: id, Status: status, Content: content}}}
}

func todoWriteNodes(id, args string, failed bool) []wire.Node {
	return []wire.Node{writeCall(id, args), resultNode(id, domain.TodoResultText, failed)}
}

func reminderNode(s string) wire.Node { return textNode(wire.RoleInjection, s) }

// branch is a write followed by sinceWrite turns, the last sinceReminder
// of them after a reminder (no reminder when sinceReminder >= sinceWrite).
func branch(args string, sinceWrite, sinceReminder int) fakeHistory {
	h := append(fakeHistory{textNode(wire.RoleUser, "go")}, todoWriteNodes("c1", args, false)...)
	if sinceReminder >= sinceWrite {
		return append(h, turns(sinceWrite)...)
	}
	h = append(h, turns(sinceWrite-sinceReminder)...)
	h = append(h, reminderNode("<todo_reminder>\nold\n</todo_reminder>"))
	return append(h, turns(sinceReminder)...)
}

func TestTodoReminder(t *testing.T) {
	n := domain.TodoReminderTurnTrigger
	first := inject.Req{Owner: owner, Branch: "b", Run: "r1", FirstOfRun: true, Tools: []string{"Bash", domain.ToolTodoWrite}}
	later := first
	later.FirstOfRun = false
	without := first
	without.Tools = []string{"Bash"}
	for _, tc := range []struct {
		name    string
		h       fakeHistory
		req     inject.Req
		want    bool
		wantErr bool
	}{
		{"due after ten turns", branch(runTestsArgs, n, n), first, true, false},
		{"reminder 10 turns ago, write 12", branch(runTestsArgs, n+2, n), first, true, false},
		{"write 9 turns ago", branch(runTestsArgs, n-1, n), first, false, false},
		{"reminder 9 turns ago", branch(runTestsArgs, n, n-1), first, false, false},
		{"empty list", branch(`{"todos":[]}`, n, n), first, false, false},
		{"completed list", branch(`{"todos":[{"content":"a","activeForm":"A","status":"completed"}]}`, n, n), first, false, false},
		{"failed write", append(append(fakeHistory{}, todoWriteNodes("c1", runTestsArgs, true)...), turns(50)...), first, false, false},
		{"error text result", append(fakeHistory{writeCall("c1", runTestsArgs),
			resultNode("c1", "[error] tool call failed", false)}, turns(50)...), first, false, false},
		{"other injection is not a reminder", append(branch(runTestsArgs, n, n), reminderNode("<memory>x</memory>")), first, true, false},
		{"not the run's first request", branch(runTestsArgs, n, n), later, false, false},
		{"run lacks TodoWrite", branch(runTestsArgs, n, n), without, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := tc.req
			req.Entries = timelineOf(tc.h)
			nodes, err := app.NewTodoReminder().Contribute(testCtx(t), req)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want error %v", err, tc.wantErr)
			}
			if got := len(nodes) == 1; got != tc.want || len(nodes) > 1 {
				t.Fatalf("reminded = %v (%d nodes), want %v", got, len(nodes), tc.want)
			}
			if tc.want {
				checkReminder(t, nodes[0])
			}
		})
	}
}

func checkReminder(t *testing.T, n wire.Node) {
	t.Helper()
	if n.Role != wire.RoleInjection || len(n.Parts) != 1 {
		t.Fatalf("reminder node = %+v", n)
	}
	got := n.Parts[0].(wire.Text).Text
	for _, want := range []string{"<todo_reminder>", "hasn't been used recently", "[in_progress] Run tests", "activeForm: Running tests"} {
		if !strings.Contains(got, want) {
			t.Fatalf("reminder lacks %q:\n%s", want, got)
		}
	}
}

// A reminder resets only its own counter: ten turns after it, with the
// write further back, the next one is due again.
func TestTodoReminderRepeats(t *testing.T) {
	n := domain.TodoReminderTurnTrigger
	req := inject.Req{Owner: owner, Branch: "b", Run: "r", FirstOfRun: true, Tools: []string{domain.ToolTodoWrite}}
	h := branch(runTestsArgs, n, n)
	req.Entries = timelineOf(h)
	nodes, err := app.NewTodoReminder().Contribute(testCtx(t), req)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("first reminder: %v, %d nodes", err, len(nodes))
	}
	h = append(h, nodes[0])
	for i := range n {
		h = append(h, turns(1)...)
		req.Entries = timelineOf(h)
		got, err := app.NewTodoReminder().Contribute(testCtx(t), req)
		if err != nil {
			t.Fatal(err)
		}
		if due := i == n-1; (len(got) == 1) != due {
			t.Fatalf("after %d turns: %d reminders, want due=%v", i+1, len(got), due)
		}
	}
}

// A reminder committed in-place at the tail of Body resets TurnsSinceReminder
// to zero on fold, so a retry or crash takeover before any assistant turn
// commits (FirstOfRun still true) emits no duplicate reminder. ContextEpoch
// and ContextDelta RoleInjection nodes never falsely reset the counter.
func TestTodoReminderTakeoverIdempotency(t *testing.T) {
	n := domain.TodoReminderTurnTrigger
	rem := app.NewTodoReminder()
	req := inject.Req{Owner: owner, Branch: "b", Run: "r1", FirstOfRun: true, Tools: []string{domain.ToolTodoWrite}}

	// ContextEpoch / ContextDelta entries in Body, legacy nodes and native
	// entries alike, do not suppress a due reminder, even if their rendered
	// text were to start with <todo_reminder>\n.
	h := append(branch(runTestsArgs, n, n),
		wire.Node{
			Role:         wire.RoleInjection,
			Origin:       wire.Origin{Run: "r1"},
			ContextEpoch: &wire.ContextEpoch{Reason: wire.EpochReasonInitial},
			Parts:        wire.Parts{wire.Text{Text: "<todo_reminder>\nnot a todo reminder\n</todo_reminder>"}},
		},
		wire.Node{
			Role:         wire.RoleInjection,
			Origin:       wire.Origin{Run: "r1"},
			ContextDelta: &wire.ContextDelta{},
			Parts:        wire.Parts{wire.Text{Text: "<todo_reminder>\ndelta text\n</todo_reminder>"}},
		},
	)
	native := []wire.PathEntry{
		{Ref: wire.NodeRef{Branch: "b", Seq: 900}, Entry: wire.ContextEpochEntry{Text: "<todo_reminder>\nnot a todo reminder\n</todo_reminder>",
			ContextEpoch: wire.ContextEpoch{Reason: wire.EpochReasonInitial}}},
		{Ref: wire.NodeRef{Branch: "b", Seq: 901}, Entry: wire.ContextDeltaEntry{Text: "<todo_reminder>\ndelta text\n</todo_reminder>"}},
	}
	req.Entries = append(timelineOf(h), native...)
	nodes, err := rem.Contribute(testCtx(t), req)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("initial boundary: err=%v nodes=%d, want 1", err, len(nodes))
	}
	checkReminder(t, nodes[0])

	// Commit the emitted reminder in-place in Body with Origin.Run set, then
	// simulate crash takeover with FirstOfRun still true (0 assistant turns
	// committed since).
	committed := nodes[0]
	committed.Origin = wire.Origin{Run: "r1"}
	req.Entries = timelineOf(append(h, committed))
	req.Run = "r1"
	again, err := rem.Contribute(testCtx(t), req)
	if err != nil {
		t.Fatalf("takeover Contribute: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("takeover emitted %d duplicate reminder(s), want 0", len(again))
	}
}

// timelineOf is h as the loop hands it to a contributor, each node at its
// own ref.
func timelineOf(h []wire.Node) []wire.PathEntry {
	out := make([]wire.PathEntry, len(h))
	for i, n := range h {
		out[i] = wire.PathEntry{Ref: wire.NodeRef{Branch: "b", Seq: kernel.Seq(i + 2)}, Entry: n}
	}
	return out
}
