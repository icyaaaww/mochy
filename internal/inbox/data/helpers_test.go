package data_test

import (
	"context"
	"sync"
	"time"

	"github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// recorder keeps the facts of committed Txs, as the Listing folds a
// writer's facts only in that writer's Tx.
type recorder struct {
	mu    sync.Mutex
	facts []app.Fact
}

func (r *recorder) add(fs ...app.Fact) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.facts = append(r.facts, fs...)
}

// txFacts is one Tx's sink.
type txFacts struct{ fs []app.Fact }

func (t *txFacts) Publish(_ context.Context, f app.Fact) error {
	t.fs = append(t.fs, f)
	return nil
}

// facts returns the facts committed since the last call.
func (h *harness) facts() []app.Fact {
	h.rec.mu.Lock()
	defer h.rec.mu.Unlock()
	out := h.rec.facts
	h.rec.facts = nil
	return out
}

// atomic is the commands' Deps over the store. Each Tx's facts go to the
// recorder once it commits instead of to the list, which these cases do
// not hold.
func (h *harness) atomic() app.Deps {
	return app.Deps{Tx: h.db, Bind: func(tx store.Tx, _ app.FactSink) app.Repos {
		sink := &txFacts{}
		tx.OnCommit(func() { h.rec.add(sink.fs...) })
		return h.st.Bind(tx, sink)
	}}
}

func types(fs []app.Fact) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.FactType()
	}
	return out
}

func turn(owner, branch, key string) app.NewItem {
	return app.NewItem{Owner: kernel.OwnerID(owner), Branch: kernel.BranchID(branch), Kind: domain.Turn,
		Content: domain.Content{Text: "hi " + key}, Mode: domain.Queued, Key: domain.IdempotencyKey(key)}
}

func taskNotice(owner, branch, exec string) app.NewItem {
	in := turn(owner, branch, exec)
	in.Kind = domain.TaskNotice
	in.Content = domain.Content{Text: "done", Notice: domain.Notice{Source: "background_task:" + exec, Status: "completed"}}
	return in
}

func (h *harness) enqueue(in app.NewItem) (domain.Item, bool) {
	h.t.Helper()
	var it domain.Item
	var inserted bool
	must(h.t, "enqueue", h.tx(func(r app.Repos) error {
		var err error
		it, inserted, err = app.EnqueueIn(context.Background(), r, h.clock.now, in)
		return err
	}))
	return it, inserted
}

var twoChoices = []domain.Prompt{{Text: "pick", Options: []domain.Option{{Label: "a"}, {Label: "b"}}}}

// spec is a question asked by the root run of branch b.
func spec(owner, b, run, call string) domain.AskSpec {
	return domain.AskSpec{Owner: kernel.OwnerID(owner), Branch: kernel.BranchID(b), RootBranch: kernel.BranchID(b),
		Run: kernel.RunID(run), RootRun: kernel.RunID(run), ToolCallID: call,
		Policy: domain.AwayPolicy{AwayTimeout: time.Minute},
		Intent: domain.AskIntent{Kind: domain.KindQuestion, Prompts: twoChoices}}
}

func approvalSpec(owner, b, run, call, machine string) domain.AskSpec {
	s := spec(owner, b, run, call)
	s.Intent = domain.AskIntent{Kind: domain.KindApproval,
		Subject: &domain.ApprovalSubject{Kind: domain.MountMachine, Target: machine}}
	return s
}

// ask writes s's question row as inbox/app's AskIn does, without the
// question execution these store cases do not read.
func (h *harness) ask(s domain.AskSpec) domain.Question {
	h.t.Helper()
	var q domain.Question
	must(h.t, "ask", h.tx(func(r app.Repos) error {
		ctx := context.Background()
		p, err := r.Presence.Get(ctx, s.Owner, s.RootRun)
		if err != nil {
			return err
		}
		asked, _, err := domain.Ask(domain.QuestionIDFor(s.Run, s.ToolCallID), s, p, h.clock.now)
		if err != nil {
			return err
		}
		q, _, err = r.Questions.InsertIfAbsent(ctx, asked)
		return err
	}))
	return q
}

func (h *harness) question(id domain.QuestionID) (domain.Question, int64) {
	h.t.Helper()
	var q domain.Question
	var ver int64
	must(h.t, "get question", h.tx(func(r app.Repos) error {
		var err error
		q, ver, err = r.Questions.Get(context.Background(), id)
		return err
	}))
	return q, ver
}

func principal(owner string) kernel.Principal { return kernel.Principal{Owner: kernel.OwnerID(owner)} }
