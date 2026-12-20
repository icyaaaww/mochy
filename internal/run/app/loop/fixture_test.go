package loop_test

import (
	"context"
	"sync"
	"testing"
	"time"

	activitydata "github.com/mochyai/mochy/internal/activity/data"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	conversationdata "github.com/mochyai/mochy/internal/conversation/data"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	environmentdata "github.com/mochyai/mochy/internal/environment/data"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	executiondata "github.com/mochyai/mochy/internal/execution/data"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdata "github.com/mochyai/mochy/internal/inbox/data"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	modelsql "github.com/mochyai/mochy/internal/model/data/sql"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
	usagedata "github.com/mochyai/mochy/internal/usage/data"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdata "github.com/mochyai/mochy/internal/work/data"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// The real stores the attempt's writes go through. Runs are admitted by
// run/app's admission (Stores.Admit).

var ctx = context.Background()

const owner kernel.OwnerID = "u1"

var migrations = []store.Migrations{
	workdata.Migrations(), conversationdata.Migrations(), executiondata.Migrations(),
	inboxdata.Migrations(), environmentdata.Migrations(), usagedata.Migrations(), modelsql.Migrations(), activitydata.Migrations(),
}

var spec = workdomain.KindSpec{MaxAttempts: 100, Timeout: time.Minute, Retention: time.Hour,
	Backoff: workdomain.BackoffPolicy{Base: time.Second, Cap: time.Minute}}

// itemKinds gives run.attempt its WriterKey fence, tools.await its exec
// key and every other kind its id.
func itemKinds(k workdomain.KindName) (workdomain.KindSpec, error) {
	s := spec
	s.FenceKey = func(id workdomain.ItemID, _ []byte) string { return "item:" + string(id) }
	switch k {
	case runapp.KindAttempt:
		s.FenceKey = func(_ workdomain.ItemID, p []byte) string { return runapp.AttemptFenceKey(p) }
	case toolsapp.KindAwait:
		s.FenceKey = func(_ workdomain.ItemID, p []byte) string { return toolsapp.AwaitFenceKey(p) }
	}
	return s, nil
}

// fx is one process's stores on db, with the concrete stores under them,
// which the tests read directly.
type fx struct {
	runapp.Stores
	// DB is the store the Stores were taken from.
	DB           store.DB
	Registry     *wire.Registry
	Conversation *conversationdata.Store
	ExecStore    *executiondata.Store
	Inbox        *inboxdata.Store
	Work         *workdata.Store
}

// newFx is one process's stores, services and batcher on db. Every fx on
// one db shares its process identity (one DB handle is one process).
func newFx(t *testing.T, db store.DB) fx {
	t.Helper()
	clk := wallclock.Clock{}
	ws := workdata.New(db, workdata.Options{Kinds: itemKinds})
	q := workapp.NewQueue(ws, clk)
	es, err := executiondata.New(db, executiondata.BatchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	exec, err := execapp.New(execapp.Deps{Tx: db, Bind: es.Bind, Leases: db.Leases(), Holds: db.Process(),
		Batcher: es.Batcher(), Tail: es, Hints: db.Hints(), Work: q, Clock: clk, Runs: es.Runs()})
	if err != nil {
		t.Fatal(err)
	}
	// t.Context is canceled before cleanup. Let the final flush finish before closing db.
	ctx := t.Context()
	var batch sync.WaitGroup
	batchErr := make(chan error, 1)
	batch.Go(func() { batchErr <- es.Batcher().Run(ctx) })
	t.Cleanup(func() {
		batch.Wait()
		if err := <-batchErr; err != nil {
			t.Errorf("batcher: %v", err)
		}
	})
	reg := wire.NewRegistry()
	conv, inbox := conversationdata.New(db, reg), inboxdata.New(db)
	runs := runapp.NewRuns(exec)
	return fx{DB: db, Stores: runapp.Stores{Tx: db, Leases: db.Leases(), Process: db.Process(), Hints: db.Hints(), Clock: clk, Conversation: convapp.NewService(conv.Bind, conv),
		Runs: runs, BindRuns: runs.Bind, Exec: exec, Inbox: inboxapp.NewService(inbox.Bind, inbox), Work: q, Env: environmentdata.Binder(db),
		Activity: activitydata.New(db).Bind}, Registry: reg, Conversation: conv, ExecStore: es, Inbox: inbox, Work: ws}
}

// both runs fn on SQLite and, with TEST_DATABASE_DSN, PG.
func both(t *testing.T, fn func(t *testing.T, d fx)) {
	matrix.Run(t, migrations, func(t *testing.T, db store.DB) { fn(t, newFx(t, db)) })
}

// twoProcs runs fn with two processes over one store on each engine, each
// with its own execution service, batcher and stores.
func twoProcs(t *testing.T, fn func(t *testing.T, a, b fx)) {
	matrix.Run(t, migrations, func(t *testing.T, db store.DB) { fn(t, newFx(t, db), newFx(t, db)) })
}

// writes are the attempt's writes on d's stores.
func writes(d fx) *loopapp.Writes { return loopapp.NewWrites(d.Stores.Loop()) }

// plan admits a new run; tree and branch are new unless target is an
// existing branch.
func plan(t *testing.T, id string, target rundomain.AdmitTarget, tree kernel.TreeID, b kernel.BranchID) runapp.AdmissionPlan {
	t.Helper()
	key := rundomain.AdmitKey("k-" + id)
	at := rundomain.Placement{Exec: kernel.ExecID("r-" + id), Tree: tree, Branch: b}
	r, err := rundomain.Admit(rundomain.AdmitRequest{Owner: owner, Target: target, AdmitKey: key,
		Kind: rundomain.KindUser, Config: rundomain.ConfigSnapshot{Body: []byte("{}"), Mode: agentdomain.ModeChat}},
		at, nil, convdomain.BranchStatus{Tree: tree}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return runapp.AdmissionPlan{Owner: owner, Run: &r, Branch: b, Tree: tree, RootBranch: b, Key: key, Target: target,
		Message: &msg.Message{Role: "user", Content: "hi " + id}, QueueIfBusy: target.Kind == rundomain.TargetExisting}
}

func admitNew(t *testing.T, d fx, id string) runapp.AdmissionPlan {
	t.Helper()
	p := plan(t, id, rundomain.NewTree(), kernel.TreeID("t-"+id), kernel.BranchID("b-"+id))
	if c, err := d.Admit(ctx, p); err != nil || c.Queued {
		t.Fatalf("Commit = %+v, %v", c, err)
	}
	return p
}

// queue is the number of b's queued user turns.
func queue(t *testing.T, d fx, b kernel.BranchID) int {
	t.Helper()
	items, err := d.Inbox.Queue(ctx, owner, b)
	if err != nil {
		t.Fatal(err)
	}
	return len(items)
}
