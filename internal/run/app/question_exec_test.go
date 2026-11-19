package app_test

import (
	"testing"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	loopdomain "github.com/mochyai/mochy/internal/run/domain/loop"
)

// questionExec is the question child execution of r's call: its
// id is the question's.
func questionExec(t *testing.T, d fx, w loopapp.Write, r loopapp.ResultWrite) *execdomain.Execution {
	t.Helper()
	return execution(t, d, kernel.ExecID(inboxdomain.QuestionIDFor(w.Ref.Run, loopdomain.CallID(r.Key))))
}

// An ask starts a question child of the run's root execution, foreground,
// without a work item.
func TestAskStartsQuestionChild(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		w := write(t, d, "1")
		rs := adopted(t, d, &w, 2)
		rs[0].Effect, rs[0].Node = loopapp.EffectEnd, result(w, rs[0], "done", false)
		askQuestion(t, w, rs)
		if _, err := writes(d).RecordResults(ctx, w, rs); err != nil {
			t.Fatal(err)
		}
		e := questionExec(t, d, w, rs[1])
		if e == nil {
			t.Fatal("no question execution after the ask")
		}
		if e.Kind() != execdomain.KindQuestion || e.Parent() != rootExec(t, d, w) ||
			e.Delivery() != execdomain.Foreground || e.Work() != "" || e.IsEnded() {
			t.Fatalf("question execution %+v", e.Snapshot())
		}
	})
}
