package loop_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/runevent"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/tool"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// adopted commits round a1 and adopts its first n calls.
// question reads the question of r's call; a missing one is ok=false.
// endAsk is call 0 ending with a result and call 1 asking for approval.
func TestRecordEndAndAsk(t *testing.T) {
	both(t, func(t *testing.T, d fx) {
		w := write(t, d, "1")
		rs := endAsk(t, d, &w)
		h, err := writes(d).RecordResults(ctx, w, rs)
		if err != nil || h.Head == w.Expected {
			t.Fatalf("RecordResults = %+v, %v", h, err)
		}
		e := execution(t, d, rs[0].Exec)
		if !e.IsEnded() || e.Outcome().Status != execdomain.Completed {
			t.Fatalf("exec 0 state %s outcome %+v", e.State(), e.Outcome())
		}
		if _, ok := d.Exec.Live(rs[0].ExecLease); ok {
			t.Fatal("exec 0 attempt still live")
		}
		q, ok := question(t, d, w, rs[1])
		if !ok || q.Kind() != inboxdomain.KindApproval {
			t.Fatalf("question %+v, %v", q, ok)
		}
		if o, ok := concluded(t, d, q); !ok || !o.Pending() {
			t.Fatalf("question execution %+v, %v; want a live one", o, ok)
		}
		if e := execution(t, d, rs[1].Exec); e.IsEnded() {
			t.Fatal("asking exec ended")
		}
	})
}

func TestRecordFailedResult(t *testing.T) {
	both(t, func(t *testing.T, d fx) {
		w := write(t, d, "1")
		rs := adopted(t, d, &w, 1)
		rs[0].Effect, rs[0].Node = loopapp.EffectEnd, result(w, rs[0], "boom", true)
		if _, err := writes(d).RecordResults(ctx, w, rs); err != nil {
			t.Fatal(err)
		}
		if o := execution(t, d, rs[0].Exec).Outcome(); o.Status != execdomain.Failed {
			t.Fatalf("outcome %+v, want failed", o)
		}
	})
}

func TestRecordResultStagesToolCallResultWithCommit(t *testing.T) {
	both(t, func(t *testing.T, d fx) {
		w := write(t, d, "1")
		rs := adopted(t, d, &w, 1)
		rs[0].Effect, rs[0].Node = loopapp.EffectEnd, result(w, rs[0], "done", false)
		if _, err := writes(d).RecordResults(ctx, w, rs); err != nil {
			t.Fatal(err)
		}
		want, _ := rs[0].Node.Result()
		for _, c := range chunks(t, d, w) {
			if c.Kind != execdomain.ChunkData {
				continue
			}
			var ev runevent.Event
			if err := json.Unmarshal(c.Payload, &ev); err != nil {
				t.Fatal(err)
			}
			if ev.Type == runevent.ToolCallResult {
				if ev.ToolCallID != want.CallID || ev.MessageID != string(rs[0].Node.ID) {
					t.Fatalf("result event = %+v", ev)
				}
				return
			}
		}
		t.Fatal("committed result has no TOOL_CALL_RESULT event")
	})
}

func TestRecordLostFenceWritesNothing(t *testing.T) {
	both(t, func(t *testing.T, d fx) {
		w := write(t, d, "1")
		rs := endAsk(t, d, &w)
		steal(t, d, w.Ref.Lease.Key, "next")
		if _, err := writes(d).RecordResults(ctx, w, rs); !errors.Is(err, loopapp.ErrFenced) {
			t.Fatalf("RecordResults = %v, want ErrFenced", err)
		}
		if e := execution(t, d, rs[0].Exec); e.IsEnded() {
			t.Fatal("exec 0 ended under a lost fence")
		}
		if _, ok := question(t, d, w, rs[1]); ok {
			t.Fatal("question written under a lost fence")
		}
		if h := head(t, d, w.Branch); h != w.Expected {
			t.Fatalf("head moved %d -> %d", w.Expected, h)
		}
	})
}

func TestRecordBackgroundThenReplay(t *testing.T) {
	both(t, func(t *testing.T, d fx) {
		w := write(t, d, "1")
		rs := adopted(t, d, &w, 1)
		r := &rs[0]
		r.Effect, r.Node = loopapp.EffectBackground, result(w, *r, "running in background", false)
		r.Deferred = &tool.Deferred{Kind: tool.DeferBackground, Exec: r.Exec, Pos: r.Key.Pos(), Handle: []byte("h1")}
		c := writes(d)
		if _, err := c.RecordResults(ctx, w, rs); err != nil {
			t.Fatal(err)
		}
		item, _, err := d.Work.Get(ctx, workapp.RefKey(toolsapp.KindAwait, workdomain.DedupeKey(r.Exec)))
		if err != nil {
			t.Fatal(err)
		}
		e := execution(t, d, r.Exec)
		if e.Delivery() != execdomain.Background || e.Work() != workdomain.ItemID(item.ID()) || e.IsEnded() {
			t.Fatalf("exec delivery %s work %s ended %v, item %s", e.Delivery(), e.Work(), e.IsEnded(), item.ID())
		}
		if _, ok := d.Exec.Live(r.ExecLease); ok {
			t.Fatal("foreground attempt still live after handoff")
		}
		if _, err := c.RecordResults(ctx, w, rs); !errors.Is(err, loopapp.ErrSeqConflict) {
			t.Fatalf("replay = %v, want ErrSeqConflict", err)
		}
		again, _, err := d.Work.Get(ctx, workapp.RefKey(toolsapp.KindAwait, workdomain.DedupeKey(r.Exec)))
		if err != nil || again.ID() != item.ID() || execution(t, d, r.Exec).Work() != e.Work() {
			t.Fatalf("after replay item %v, %v", again.ID(), err)
		}
	})
}

func TestRecordAskTwiceOneQuestion(t *testing.T) {
	both(t, func(t *testing.T, d fx) {
		w := write(t, d, "1")
		rs := adopted(t, d, &w, 1)
		rs[0].Effect, rs[0].Approval = loopapp.EffectAsk, "m1"
		c := writes(d)
		for range 2 {
			if _, err := c.RecordResults(ctx, w, rs); err != nil {
				t.Fatal(err)
			}
		}
		var n int
		err := d.Stores.Loop().InTx(ctx, func(ctx context.Context, tx store.Tx, l *actapp.Listing) error {
			qs, err := d.Inbox.Bind(tx, inboxapp.Listed{List: l}).Questions.ByRun(ctx, w.Ref.Run)
			n = len(qs)
			return err
		})
		if err != nil || n != 1 {
			t.Fatalf("%d questions, %v; want 1", n, err)
		}
		q, _ := question(t, d, w, rs[0])
		if o, ok := concluded(t, d, q); !ok || !o.Pending() {
			t.Fatalf("question execution %+v, %v; want one live", o, ok)
		}
	})
}

func TestRecordSettleCancelled(t *testing.T) {
	both(t, func(t *testing.T, d fx) {
		w := write(t, d, "1")
		rs := adopted(t, d, &w, 1)
		rs[0].Effect, rs[0].Approval = loopapp.EffectAsk, "m1"
		c := writes(d)
		if _, err := c.RecordResults(ctx, w, rs); err != nil {
			t.Fatal(err)
		}
		rs[0].Effect = loopapp.EffectSettleCancelled
		if _, err := c.RecordResults(ctx, w, rs); err != nil {
			t.Fatal(err)
		}
		q, ok := question(t, d, w, rs[0])
		o, _ := concluded(t, d, q)
		if !ok || o != inboxdomain.Abandoned(inboxapp.ReasonUserStop) {
			t.Fatalf("question outcome %+v, %v", o, ok)
		}
		if e := execution(t, d, inboxapp.QuestionExec(q.ID())); e.State() != execdomain.StateDelivered ||
			e.Route() != execdomain.ToParent {
			t.Fatalf("question execution %s %s, want its result claimed by the close", e.State(), e.Route())
		}
	})
}

// Port of TestMountApprovalSameMachineCallsShareOneDecision,
// TestQuestionApprovalSiblingSharesEarlyDecision and
// TestDifferentMachineApprovalsAreDeferredUntilPriorToolResult, at the one
// place questions are written: an approval of the run holds from its ask
// until its call's result is committed. While it holds, another call
// asking for the same machine shares its question (no card or execution of
// its own, the same conclusion), answered or not, and one asking for
// another machine writes nothing.
func TestRecordApprovalsOneAtATime(t *testing.T) {
	both(t, func(t *testing.T, d fx) {
		w := write(t, d, "1")
		rs := adopted(t, d, &w, 4)
		for i, m := range []string{"m1", "m1", "m2", "m1"} {
			rs[i].Effect, rs[i].Approval = loopapp.EffectAsk, m
		}
		c := writes(d)
		for i := range rs[:3] {
			if _, err := c.RecordResults(ctx, w, rs[i:i+1]); err != nil {
				t.Fatal(err)
			}
		}
		first, ok := question(t, d, w, rs[0])
		if !ok || first.Shares() != "" {
			t.Fatalf("first question %+v, %v", first, ok)
		}
		shared, ok := question(t, d, w, rs[1])
		if !ok || shared.Shares() != first.ToolCallID() || shared.Concluder() != first.ID() || shared.Ref() != first.Ref() {
			t.Fatalf("same machine: %+v, %v; want it to share the first", shared, ok)
		}
		if e := execution(t, d, inboxapp.QuestionExec(shared.ID())); e != nil {
			t.Fatal("a shared question started an execution of its own")
		}
		if _, ok := question(t, d, w, rs[2]); ok {
			t.Fatal("another machine was asked while the first approval is pending")
		}
		if _, err := d.Stores.Questions().Answer(ctx, kernel.Principal{Owner: owner}, first.ID(),
			inboxdomain.Answer{Verdict: &inboxdomain.Verdict{}}); err != nil {
			t.Fatal(err)
		}
		for _, r := range []loopapp.ResultWrite{rs[2], rs[3]} {
			if _, err := c.RecordResults(ctx, w, []loopapp.ResultWrite{r}); err != nil {
				t.Fatal(err)
			}
		}
		if _, ok := question(t, d, w, rs[2]); ok {
			t.Fatal("another machine was asked before the first call's result")
		}
		if q, ok := question(t, d, w, rs[3]); !ok || q.Shares() != first.ToolCallID() {
			t.Fatalf("same machine after the answer: %+v, %v; want it to share the decision", q, ok)
		}
		rs[0].Effect, rs[0].Node, rs[0].Delivers = loopapp.EffectEnd, result(w, rs[0], "done", false), inboxapp.QuestionExec(first.ID())
		rec, err := c.RecordResults(ctx, w, rs[0:1])
		if err != nil {
			t.Fatal(err)
		}
		w.Expected = rec.Head
		if _, err := c.RecordResults(ctx, w, rs[2:3]); err != nil {
			t.Fatal(err)
		}
		if q, ok := question(t, d, w, rs[2]); !ok || q.Shares() != "" || q.Subject() != "m2" {
			t.Fatalf("after the first call's result: %+v, %v; want m2 asked", q, ok)
		}
	})
}
