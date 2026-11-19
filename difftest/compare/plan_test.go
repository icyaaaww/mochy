package compare

import (
	"strings"
	"testing"

	"github.com/mochyai/difftest/fakeup"
	"github.com/mochyai/difftest/scenario"
)

func twoBranches() scenario.Scenario {
	return scenario.Scenario{
		Name: "plan",
		Upstream: map[string][]fakeup.Reply{
			"root": {{Text: "root"}},
			"la":   {{Text: "a1"}, {Text: "a2"}},
			"lb":   {{Text: "b1"}},
		},
		Plan: &scenario.Plan{Branches: []scenario.Branch{
			{Token: "alpha", Lane: "la", Stream: "a", History: "history a"},
			{Token: "beta", Lane: "lb", Stream: "b", History: "history b"},
		}},
	}
}

func call(id, args string) fakeup.Call { return fakeup.Call{ID: id, Name: "T", Args: args} }

func request(msgs ...fakeup.Message) fakeup.Request { return fakeup.Request{Messages: msgs} }

func user(text string) fakeup.Message { return fakeup.Message{Role: "user", Text: text} }

func asks(c ...fakeup.Call) fakeup.Message { return fakeup.Message{Role: "assistant", ToolCalls: c} }

func answers(id string) fakeup.Message {
	return fakeup.Message{Role: "tool", ToolCallID: id, Text: "r"}
}

func event(typ, call string) scenario.SSEFrame {
	return scenario.SSEFrame{Event: map[string]any{"type": typ, "toolCallId": call}}
}

// args is the frame that carries a call's arguments, and with them the
// token of the branch that made it.
func args(call, delta string) scenario.SSEFrame {
	return scenario.SSEFrame{Event: map[string]any{"type": "TOOL_CALL_ARGS", "toolCallId": call, "delta": delta}}
}

// good is a record that keeps its plan: alpha's lane has two calls and
// beta's one, each token only where its branch made it.
func good() scenario.Transcript {
	return scenario.Transcript{
		Upstream: map[string][]fakeup.Request{
			"root": {request(user("open"))},
			"la": {
				request(user("A alpha")),
				request(user("A alpha"), asks(call("c1", `{"id":"alpha-1"}`)), answers("c1")),
			},
			"lb": {request(user("B beta"))},
		},
		Streams: map[string][]scenario.SSEFrame{
			"root": {event("RUN_STARTED", "")},
			"a":    {event("TOOL_CALL_START", "c1"), args("c1", `{"id":"alpha-1"}`), event("TOOL_CALL_RESULT", "c1")},
			"b":    {event("TOOL_CALL_START", "c2"), args("c2", `{"id":"beta-1"}`), event("TOOL_CALL_RESULT", "c2")},
		},
		HTTP: []scenario.HTTPFrame{
			{Step: "history a", Body: map[string]any{"messages": []any{"alpha"}}},
			{Step: "history b", Body: map[string]any{"messages": []any{"beta"}}},
			{Step: "list", Body: map[string]any{"activities": map[string]any{}}},
		},
	}
}

func TestCheckPlanAcceptsARecordThatKeepsIt(t *testing.T) {
	if diffs := CheckPlan(twoBranches(), good()); len(diffs) != 0 {
		t.Errorf("a record that keeps its plan: %s", Report(diffs))
	}
	if diffs := CheckPlan(scenario.Scenario{}, scenario.Transcript{}); diffs != nil {
		t.Errorf("a scenario with no plan has nothing to check: %v", diffs)
	}
}

// Each break of the plan is reported on the channel it happened on.
func TestCheckPlanReportsEachBreak(t *testing.T) {
	tests := []struct {
		name string
		edit func(tr *scenario.Transcript)
		want string // part of the report
	}{
		{"a model call too few", func(tr *scenario.Transcript) { tr.Upstream["la"] = tr.Upstream["la"][:1] },
			"upstream/la[1] plan invariant: model calls are the planned ones: old <invariant>, new 1, planned 2"},
		{"a model call too many", func(tr *scenario.Transcript) {
			tr.Upstream["lb"] = append(tr.Upstream["lb"], request(user("B beta")))
		}, "upstream/lb[2] plan invariant: model calls are the planned ones"},
		{"a lane the script does not name", func(tr *scenario.Transcript) {
			tr.Upstream["stray"] = []fakeup.Request{request(user("x"))}
		}, "upstream/stray[0] plan invariant: model calls are the planned ones: old <invariant>, new 1 in a lane the script does not name"},
		{"beta's token in alpha's lane", func(tr *scenario.Transcript) {
			tr.Upstream["la"][1] = request(user("A alpha"), asks(call("c1", `{"id":"beta-9"}`)), answers("c1"))
		}, "upstream/la[0] plan invariant: a branch's token is only in what the branch made: old <invariant>, new token beta of another branch"},
		{"alpha's token in beta's history", func(tr *scenario.Transcript) {
			tr.HTTP[1].Body = map[string]any{"messages": []any{"beta", "alpha"}}
		}, "http/history b[0] plan invariant: a branch's token is only in what the branch made"},
		{"alpha's token in the list", func(tr *scenario.Transcript) {
			tr.HTTP[2].Body = map[string]any{"title": "alpha"}
		}, "http/list[0] plan invariant: a branch's token is only in what the branch made"},
		{"a branch's token missing from its stream", func(tr *scenario.Transcript) {
			tr.Streams["a"] = []scenario.SSEFrame{event("TOOL_CALL_START", "c1"), args("c1", `{}`), event("TOOL_CALL_RESULT", "c1")}
		}, "streams/a[0] plan invariant: a branch's token is in what the branch made: old <invariant>, new token alpha missing"},
		{"the other branch's token in this stream", func(tr *scenario.Transcript) {
			tr.Streams["a"] = append(tr.Streams["a"], args("c1", `{"id":"beta-1"}`))
		}, "streams/a[0] plan invariant: a branch's token is only in what the branch made: old <invariant>, new token beta of another branch"},
		{"a tool call with no result", func(tr *scenario.Transcript) {
			tr.Upstream["la"][1] = request(user("A alpha"), asks(call("c1", `{"id":"alpha-1"}`)))
		}, "upstream/la[1] plan invariant: every tool call has one result: old <invariant>, new call c1: 1 times, 0 results"},
		{"a tool call answered twice", func(tr *scenario.Transcript) {
			tr.Upstream["la"][1] = request(user("A alpha"), asks(call("c1", `{"id":"alpha-1"}`)), answers("c1"), answers("c1"))
		}, "upstream/la[1] plan invariant: every tool call has one result: old <invariant>, new call c1: 1 times, 2 results"},
		{"a result with no call", func(tr *scenario.Transcript) {
			tr.Upstream["la"][1] = request(user("A alpha"), answers("c9"))
		}, "upstream/la[1] plan invariant: every tool result answers a call: old <invariant>, new result of c9 with no call"},
		{"a call sent twice", func(tr *scenario.Transcript) {
			tr.Upstream["la"][1] = request(user("A alpha"), asks(call("c1", `{"id":"alpha-1"}`), call("c1", `{"id":"alpha-1"}`)), answers("c1"))
		}, "call c1: 2 times, 1 results"},
		{"a stream result twice", func(tr *scenario.Transcript) {
			tr.Streams["a"] = append(tr.Streams["a"], event("TOOL_CALL_RESULT", "c1"))
		}, "streams/a[0] plan invariant: every tool call has one result: old <invariant>, new call c1: started 1 times, 2 results"},
		{"a stream result with no start", func(tr *scenario.Transcript) {
			tr.Streams["a"] = append(tr.Streams["a"], event("TOOL_CALL_RESULT", "c7"))
		}, "streams/a[0] plan invariant: every tool result answers a call: old <invariant>, new result of c7 with no start"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := good()
			tt.edit(&tr)
			report := Report(CheckPlan(twoBranches(), tr))
			if !strings.Contains(report, tt.want) {
				t.Errorf("report:\n%s\nwant a line with %q", report, tt.want)
			}
		})
	}
}
