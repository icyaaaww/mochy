package loop_test

import (
	"context"
	"errors"
	"testing"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	loopdomain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest"
)

func acquire(t *testing.T, d fx, b kernel.BranchID) kernel.LeaseRef {
	t.Helper()
	var l kernel.LeaseRef
	err := d.DB.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		var err error
		l, err = storetest.Take(t, d.DB, tx, kernel.WriterKey(b))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// write admits a new run and holds its writer lease at the branch head.
func write(t *testing.T, d fx, id string) loopapp.Write {
	t.Helper()
	p := admitNew(t, d, id)
	return runWrite(t, d, p.Run.ID, acquire(t, d, p.Branch))
}

func head(t *testing.T, d fx, b kernel.BranchID) kernel.Seq {
	t.Helper()
	h, err := d.Stores.Conversation.ReadMessages(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	return h.View.Head
}

func open(t *testing.T, d fx, w loopapp.Write) {
	t.Helper()
	if _, err := writes(d).OpenStream(ctx, w, 1, loopapp.Resume{}); err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
}

func chunks(t *testing.T, d fx, w loopapp.Write) []execdomain.Chunk {
	t.Helper()
	var cs []execdomain.Chunk
	err := d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		cs, err = d.ExecStore.Bind(tx).Stream().ReadRange(ctx, kernel.ExecOf(w.Ref.Run), 1, 100)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func count(cs []execdomain.Chunk, k execdomain.ChunkKind) int {
	n := 0
	for _, c := range cs {
		if c.Kind == k {
			n++
		}
	}
	return n
}

func pending(t *testing.T, d fx, b kernel.BranchID, at inboxdomain.Boundary) []loopdomain.InputItem {
	t.Helper()
	items, err := d.Stores.Inbox.Claimable(ctx, b, at)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]loopdomain.InputItem, len(items))
	for i, it := range items {
		out[i] = loopdomain.InputItem{ID: string(it.ID()), Seq: kernel.Seq(it.Seq())}
	}
	return out
}

func assistant(w loopapp.Write, id string) loopapp.RoundWrite {
	return loopapp.RoundWrite{Round: 1, Node: wire.Node{ID: kernel.NodeID(id), Role: wire.RoleAssistant,
		Origin: wire.Origin{Run: w.Ref.Run}, Parts: wire.Parts{wire.Text{Text: "ok " + id}}}}
}

func execCall(w loopapp.Write, n int) loopapp.ExecStart {
	k := loopdomain.CallKey{Node: "a1", Ordinal: n}
	return loopapp.ExecStart{Key: k, Exec: loopdomain.ExecOf(w.Ref.Run, k), Name: "shell"}
}

func round(t *testing.T, d fx, w *loopapp.Write) {
	t.Helper()
	open(t, d, *w)
	rw := assistant(*w, "a1")
	for i := range 2 {
		rw.Node.Parts = append(rw.Node.Parts, wire.ToolCall{CallID: loopdomain.CallID(execCall(*w, i).Key), Name: "shell", Args: "{}"})
	}
	res, err := writes(d).CommitRound(ctx, *w, rw)
	if err != nil {
		t.Fatal(err)
	}
	w.Expected = res.Head
}

func execution(t *testing.T, d fx, exec kernel.ExecID) *execdomain.Execution {
	t.Helper()
	var e *execdomain.Execution
	err := d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		e, _, err = d.ExecStore.Bind(tx).Executions().Get(ctx, exec)
		return err
	})
	if errors.Is(err, execapp.ErrNotFound) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func rootExec(t *testing.T, _ fx, w loopapp.Write) kernel.ExecID {
	t.Helper()
	return kernel.ExecOf(w.Ref.Run)
}

func steal(t *testing.T, d fx, key, _ string) kernel.LeaseRef {
	t.Helper()
	return storetest.TakeOver(t, d.DB, key, false)
}

func takeBack(t *testing.T, d fx, old kernel.LeaseRef) kernel.LeaseRef {
	t.Helper()
	storetest.TakeOver(t, d.DB, old.Key, true)
	var l kernel.LeaseRef
	err := d.DB.InTx(ctx, func(_ context.Context, tx store.Tx) (err error) {
		l, err = storetest.Take(t, d.DB, tx, old.Key)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func adopted(t *testing.T, d fx, w *loopapp.Write, n int) []loopapp.ResultWrite {
	t.Helper()
	round(t, d, w)
	starts := make([]loopapp.ExecStart, n)
	for i := range starts {
		starts[i] = execCall(*w, i)
	}
	leases, err := writes(d).AdoptExecs(ctx, *w, starts)
	if err != nil {
		t.Fatal(err)
	}
	rs := make([]loopapp.ResultWrite, n)
	for i, s := range starts {
		rs[i] = loopapp.ResultWrite{Key: s.Key, Exec: s.Exec, ExecLease: leases[s.Exec]}
	}
	return rs
}

func result(w loopapp.Write, r loopapp.ResultWrite, text string, isErr bool) *wire.Node {
	n := loopapp.ResultNode(kernel.NodeID("r-"+loopdomain.CallID(r.Key)), w.Ref.Run, loopdomain.CallID(r.Key), "shell", text, isErr)
	return &n
}

func question(t *testing.T, d fx, w loopapp.Write, r loopapp.ResultWrite) (inboxdomain.Question, bool) {
	t.Helper()
	var q inboxdomain.Question
	err := d.Stores.Loop().InTx(ctx, func(ctx context.Context, tx store.Tx, l *actapp.Listing) error {
		var err error
		q, _, err = d.Inbox.Bind(tx, inboxapp.Listed{List: l}).Questions.GetByCall(ctx, w.Ref.Run, loopdomain.CallID(r.Key))
		return err
	})
	if errors.Is(err, inboxapp.ErrNotFound) {
		return q, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return q, true
}

// concluded is how q concluded, read from its question execution (zero
// while it is live); ok is false when it has none.
func concluded(t *testing.T, d fx, q inboxdomain.Question) (inboxdomain.Outcome, bool) {
	t.Helper()
	e := execution(t, d, inboxapp.QuestionExec(q.ID()))
	if e == nil {
		return inboxdomain.Outcome{}, false
	}
	o, err := inboxapp.QuestionOutcome(e.IsEnded(), e.Result())
	if err != nil {
		t.Fatal(err)
	}
	return o, true
}

func endAsk(t *testing.T, d fx, w *loopapp.Write) []loopapp.ResultWrite {
	rs := adopted(t, d, w, 2)
	rs[0].Effect, rs[0].Node = loopapp.EffectEnd, result(*w, rs[0], "done", false)
	rs[1].Effect, rs[1].Approval = loopapp.EffectAsk, "m1"
	return rs
}

func stopFrom(t *testing.T, b fx, w loopapp.Write, r execdomain.CancelReason) {
	t.Helper()
	if _, err := b.Exec.Cancel(ctx, execapp.CancelCmd{Owner: owner, ID: rootExec(t, b, w), Reason: r}); err != nil {
		t.Fatalf("Cancel on b: %v", err)
	}
}

func answered(t *testing.T, d fx, id string) loopapp.Write {
	t.Helper()
	w := write(t, d, id)
	open(t, d, w)
	c := writes(d)
	got, err := c.ClaimInputs(ctx, w, loopdomain.ClaimPlan{Items: pending(t, d, w.Branch, inboxdomain.RoundBoundary)}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.Expected = got.Head
	res, err := c.CommitRound(ctx, w, assistant(w, "a"+id))
	if err != nil {
		t.Fatal(err)
	}
	w.Expected = res.Head
	return w
}

func regen(t *testing.T, id string, src loopapp.Write, target rundomain.AdmitTarget) runapp.AdmissionPlan {
	t.Helper()
	p := plan(t, id, target, src.Tree, kernel.BranchID("b-"+id))
	p.Message = nil
	return p
}

func branchRender(t *testing.T, d fx, b kernel.BranchID) []string {
	t.Helper()
	h, err := d.Stores.Conversation.ReadMessages(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	ms := messagesOf(t, h)
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = string(m.Msg.Role) + ":" + m.Msg.Content
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func firstNo(t *testing.T, d fx, b kernel.BranchID) int64 {
	t.Helper()
	h, err := d.Conversation.BranchRows(ctx, owner, b)
	if err != nil || len(h.Rows) == 0 {
		t.Fatalf("rows %+v, %v", h.Rows, err)
	}
	return h.Rows[0].No
}
