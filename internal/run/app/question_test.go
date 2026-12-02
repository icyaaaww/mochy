package app_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	loopdomain "github.com/mochyai/mochy/internal/run/domain/loop"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	inboxtool "github.com/mochyai/mochy/internal/inbox/tool"
	"github.com/mochyai/mochy/internal/msg/wire"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/tool"
)

// askQuestion is call 1 asking AskUserQuestion with the model's id.
func askQuestion(t *testing.T, w loopapp.Write, rs []loopapp.ResultWrite) {
	t.Helper()
	in, err := json.Marshal(inboxdomain.AskIntent{Kind: inboxdomain.KindQuestion, Prompts: []inboxdomain.Prompt{
		{Text: "Which DB?", Options: []inboxdomain.Option{{Label: "Postgres"}, {Label: "MySQL"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	rs[1].Effect, rs[1].WireID = loopapp.EffectAsk, loopdomain.CallID(rs[1].Key)
	rs[1].Deferred = &tool.Deferred{Kind: tool.DeferQuestion, Exec: rs[1].Exec, Pos: rs[1].Key.Pos(), Intent: in}
}

// askEvents are the ask_user_question values in cs.
func askEvents(t *testing.T, cs []execdomain.Chunk) []runevent.AskUserQuestion {
	t.Helper()
	var out []runevent.AskUserQuestion
	for _, c := range cs {
		var ev runevent.Event
		if json.Unmarshal(c.Payload, &ev) != nil || ev.Name != runevent.AskUserQuestionName {
			continue
		}
		var v runevent.AskUserQuestion
		if err := json.Unmarshal(ev.Value, &v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	return out
}

// code:inbox#23: the question is shown pending, with the model's call id
// and a countdown (nobody watches), in the Tx that asks it.
func TestRecordAskShowsPending(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		d.Away = inboxdomain.AwayPolicy{AwayTimeout: 30 * time.Second}
		w := write(t, d, "1")
		rs := adopted(t, d, &w, 2)
		rs[0].Effect, rs[0].Node = loopapp.EffectEnd, result(w, rs[0], "done", false)
		askQuestion(t, w, rs)
		if _, err := writes(d).RecordResults(ctx, w, rs); err != nil {
			t.Fatal(err)
		}
		q, ok := question(t, d, w, rs[1])
		if !ok || q.WireCall() != rs[1].WireID {
			t.Fatalf("question %+v, %v", q.Snapshot(), ok)
		}
		evs := askEvents(t, chunks(t, d, w))
		if len(evs) != 1 || evs[0].QuestionID != string(q.ID()) || evs[0].ToolCallID != rs[1].WireID ||
			evs[0].Status != runevent.QuestionPending || evs[0].ExpiresInMS == nil || evs[0].TimeoutMS != 30000 {
			t.Fatalf("events %+v", evs)
		}
	})
}

// Port of TestEndedTaskSettlesItsQuestionTruthfully: a parked
// question of a run that ends is settled cancelled, and its result says
// whether the user's stop ended it, with the card and the stream events.
func TestRunEndSettlesQuestionTruthfully(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		reason execdomain.CancelReason
		o      execdomain.Outcome
		want   string
	}{
		{"a run the user stopped", execdomain.UserStop, rundomain.Stopped(), "the user stopped the run"},
		{"a run cancelled otherwise", execdomain.ParentCascade, rundomain.Stopped(), "the run ended before the user answered"},
		{"a failed run", "", rundomain.Failed(runevent.FailureInternal), "the run ended before the user answered"},
	} {
		t.Run(c.name, func(t *testing.T) {
			twoProcs(t, time.Minute, func(t *testing.T, a, b fx) {
				w, in := claimed(t, a, "1", time.Minute)
				rs := adopted(t, a, &w, 2)
				rs[0].Effect, rs[0].Node = loopapp.EffectEnd, result(w, rs[0], "done", false)
				askQuestion(t, w, rs)
				h, err := writes(a).RecordResults(ctx, w, rs)
				if err != nil {
					t.Fatal(err)
				}
				w.Expected = h.Head
				if c.reason != "" {
					stopFrom(t, b, w, c.reason)
				}
				if err := a.Stores.EndRun(ctx, endPlan(t, a, w.Ref.Run, in.Lease, c.o)); err != nil {
					t.Fatal(err)
				}
				q, _ := question(t, a, w, rs[1])
				if o := concluded(t, a, q); o.Kind != inboxdomain.OutcomeAbandoned {
					t.Fatalf("outcome %+v", o)
				}
				es := entries(t, a, w.Branch, w.Expected)
				n, ok := es[0].(wire.Node)
				if !ok || n.Role != wire.RoleTool || len(n.Parts) != 1 {
					t.Fatalf("first entry %+v, want the question's own result", es[0])
				}
				r, _ := n.Parts[0].(wire.ToolResult)
				text := r.Content
				if r.CallID != rs[1].WireID || !strings.Contains(text, c.want) ||
					(c.reason != execdomain.UserStop && strings.Contains(text, "the user stopped")) {
					t.Fatalf("result %+v %q, want %q", r, text, c.want)
				}
				if got := string(n.Display); got != `{"`+inboxtool.CardKey+`":{"status":"cancelled"}}` {
					t.Fatalf("display %s", got)
				}
				cs := chunks(t, a, w)
				evs := askEvents(t, cs)
				if len(evs) != 2 || evs[0].QuestionID != string(q.ID()) || evs[1].QuestionID != string(q.ID()) ||
					evs[1].Status != runevent.QuestionCancelled || evs[1].ToolCallID != rs[1].WireID {
					t.Fatalf("events %+v, want pending then cancelled", evs)
				}
				if got := tail(t, cs, 3); got != "CUSTOM ask_user_question,TOOL_CALL_RESULT ,CUSTOM tool_result_metadata" {
					t.Fatalf("result events %s", got)
				}
			})
		})
	}
}

// tail is the type and name of the last n data events of cs before the
// seal and withdraw frames, in order.
func tail(t *testing.T, cs []execdomain.Chunk, n int) string {
	t.Helper()
	var all []string
	for _, c := range cs {
		var ev runevent.Event
		if c.Kind != execdomain.ChunkData || json.Unmarshal(c.Payload, &ev) != nil || ev.Name == runevent.InboxWithdrawnName {
			continue
		}
		if ev.Type == runevent.ToolCallResult || ev.Type == runevent.Custom {
			all = append(all, string(ev.Type)+" "+ev.Name)
		}
	}
	if len(all) < n {
		return strings.Join(all, ",")
	}
	return strings.Join(all[len(all)-n:], ",")
}

// A mount approval still pending when the run ends gets its card ended
// cancelled, with its own prompt, live and on the result node, as the old
// cancelQuestions settled a gate: the client stops waiting on it. The
// model reads the call as cut off.
func TestRunEndSettlesApprovalCard(t *testing.T) {
	t.Parallel()
	twoProcs(t, time.Minute, func(t *testing.T, a, b fx) {
		w, claim := claimed(t, a, "1", time.Minute)
		rs := adopted(t, a, &w, 2)
		rs[0].Effect, rs[0].Node = loopapp.EffectEnd, result(w, rs[0], "done", false)
		in, err := json.Marshal(inboxdomain.AskIntent{Kind: inboxdomain.KindApproval,
			Subject: &inboxdomain.ApprovalSubject{Kind: inboxdomain.MountMachine, Target: "m1", Scope: inboxdomain.ScopeSession},
			Approval: &inboxdomain.ApprovalPrompt{Question: "Use m1?", Header: "Computer",
				Options: []inboxdomain.Option{{Label: "Allow"}, {Label: "Deny"}}, Default: "Deny"}})
		if err != nil {
			t.Fatal(err)
		}
		rs[1].Effect, rs[1].WireID = loopapp.EffectAsk, loopdomain.CallID(rs[1].Key)
		rs[1].Deferred = &tool.Deferred{Kind: tool.DeferQuestion, Exec: rs[1].Exec, Pos: rs[1].Key.Pos(), Intent: in}
		h, err := writes(a).RecordResults(ctx, w, rs)
		if err != nil {
			t.Fatal(err)
		}
		w.Expected = h.Head
		stopFrom(t, b, w, execdomain.UserStop)
		if err := a.Stores.EndRun(ctx, endPlan(t, a, w.Ref.Run, claim.Lease, rundomain.Stopped())); err != nil {
			t.Fatal(err)
		}
		q, _ := question(t, a, w, rs[1])
		if q.Kind() != inboxdomain.KindApproval {
			t.Fatalf("question kind %s", q.Kind())
		}
		es := entries(t, a, w.Branch, w.Expected)
		n, ok := es[0].(wire.Node)
		if !ok || n.Role != wire.RoleTool || len(n.Parts) != 1 {
			t.Fatalf("first entry %+v, want the approval's own result", es[0])
		}
		if r, _ := n.Parts[0].(wire.ToolResult); r.CallID != rs[1].WireID || r.Content != loopdomain.TextAborted {
			t.Fatalf("result %+v", r)
		}
		var d map[string]struct {
			Status string          `json:"status"`
			Prompt json.RawMessage `json:"prompt"`
		}
		if err := json.Unmarshal(n.Display, &d); err != nil || d[inboxtool.CardKey].Status != "cancelled" {
			t.Fatalf("display %s", n.Display)
		}
		cs := chunks(t, a, w)
		evs := askEvents(t, cs)
		if len(evs) != 2 || evs[1].Status != runevent.QuestionCancelled || evs[1].ToolCallID != rs[1].WireID {
			t.Fatalf("events %+v, want pending then cancelled", evs)
		}
		if len(evs[0].Prompt) == 0 || string(evs[1].Prompt) != string(evs[0].Prompt) || string(d[inboxtool.CardKey].Prompt) != string(evs[0].Prompt) {
			t.Fatalf("prompt pending %s, cancelled %s, card %s; want the same", evs[0].Prompt, evs[1].Prompt, d[inboxtool.CardKey].Prompt)
		}
		if got := tail(t, cs, 3); got != "CUSTOM ask_user_question,TOOL_CALL_RESULT ,CUSTOM tool_result_metadata" {
			t.Fatalf("result events %s", got)
		}
	})
}
