package loop_test

import (
	"context"

	"errors"
	"fmt"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"testing"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	convapp "github.com/mochyai/mochy/internal/conversation/app"

	execapp "github.com/mochyai/mochy/internal/execution/app"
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
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// The ids the contract cases write under.
const (
	subjectRun    kernel.RunID    = "run"
	subjectOwner  kernel.OwnerID  = "owner"
	subjectTree   kernel.TreeID   = "tree"
	subjectBranch kernel.BranchID = "branch"
	// subjectExec is the run's root execution, the same id.
	subjectExec = kernel.ExecID(subjectRun)
)

// subject is the attempt's writes and execution's tool streams over one
// database holding one admitted run on an empty branch.
type subject struct {
	*loopapp.Writes
	execapp.ToolExecs

	t     *testing.T
	d     fx
	lease kernel.LeaseRef
	// items maps the cases' input ids to inbox item ids.
	items map[string]inboxdomain.ItemID
	// adopted are the exec keys the current gen took.
	adopted map[kernel.ExecID]bool
}

func newSubject(t *testing.T, db store.DB) *subject {
	t.Helper()
	d := newFx(t, db)
	r, err := rundomain.Admit(rundomain.AdmitRequest{Owner: subjectOwner, Target: rundomain.NewTree(), AdmitKey: "k",
		Kind: rundomain.KindUser, Config: rundomain.ConfigSnapshot{Body: []byte("{}"), Mode: agentdomain.ModeChat}},
		rundomain.Placement{Exec: subjectExec, Tree: subjectTree, Branch: subjectBranch}, nil,
		convdomain.BranchStatus{Tree: subjectTree}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// No message: the cases queue their own inputs.
	p := runapp.AdmissionPlan{Owner: r.Owner, Run: &r, Branch: subjectBranch, Tree: subjectTree, RootBranch: subjectBranch, Key: "k",
		Target: rundomain.NewTree()}
	if _, err := d.Admit(t.Context(), p); err != nil {
		t.Fatalf("admit: %v", err)
	}
	return &subject{Writes: writes(d), ToolExecs: execapp.NewToolExecs(d.Exec), t: t, d: d,
		items: map[string]inboxdomain.ItemID{}, adopted: map[kernel.ExecID]bool{}}
}

func (s *subject) Branch() kernel.BranchID { return subjectBranch }

// ReadMessages is the branch's committed history.
func (s *subject) ReadMessages(ctx context.Context, b kernel.BranchID) (convapp.History, error) {
	return s.d.Stores.Conversation.ReadMessages(ctx, b)
}

func (s *subject) inTx(fn func(ctx context.Context, tx store.Tx) error) {
	s.t.Helper()
	if err := s.d.DB.InTx(s.t.Context(), fn); err != nil {
		s.t.Fatal(err)
	}
}

// TakeLease moves the writer lease to a new gen, as run.attempt's claim
// after the old holder died does. The old gen is gone with its process, so
// its exec keys are left to that dead process too.
func (s *subject) TakeLease() kernel.LeaseRef {
	for e := range s.adopted {
		storetest.Crash(s.t, s.d.DB, kernel.ExecFenceKey(e))
	}
	clear(s.adopted)
	if s.lease.Gen > 0 {
		storetest.Crash(s.t, s.d.DB, s.lease.Key)
	}
	s.inTx(func(_ context.Context, tx store.Tx) error {
		var err error
		s.lease, err = storetest.Take(s.t, s.d.DB, tx, kernel.WriterKey(subjectBranch))
		return err
	})
	return s.lease
}

func (s *subject) AdoptExecs(ctx context.Context, w loopapp.Write, starts []loopapp.ExecStart) (map[kernel.ExecID]kernel.LeaseRef, error) {
	got, err := s.Writes.AdoptExecs(ctx, w, starts)
	for e := range got {
		s.adopted[e] = true
	}
	return got, err
}

// HoldsExec checks l in a Tx: a moved gen or a released key is ErrFenced.
func (s *subject) HoldsExec(ctx context.Context, l kernel.LeaseRef) error {
	err := s.d.DB.InTx(ctx, func(_ context.Context, tx store.Tx) error { return s.d.DB.Leases().Check(tx, l) })
	if errors.Is(err, store.ErrLeaseLost) {
		return fmt.Errorf("%w: %w", loopapp.ErrFenced, err)
	}
	return err
}

// AddInput queues a send-now Turn whose text is id, claimable at a round
// boundary and at run start. The inbox assigns the seq.
func (s *subject) AddInput(id string, _ kernel.Seq) {
	err := s.d.Stores.Loop().InTx(s.t.Context(), func(ctx context.Context, tx store.Tx, l *actapp.Listing) error {
		r := s.d.Inbox.Bind(tx, inboxapp.Listed{List: l})
		it, _, err := inboxapp.EnqueueIn(ctx, r, time.Now(), inboxapp.NewItem{Owner: subjectOwner,
			Branch: subjectBranch, Kind: inboxdomain.Turn, Mode: inboxdomain.SendNow,
			Content: inboxdomain.Content{Text: id}, Key: inboxdomain.IdempotencyKey(id)})
		s.items[id] = it.ID()
		return err
	})
	if err != nil {
		s.t.Fatal(err)
	}
}

func (s *subject) WithdrawInput(id string) {
	err := inboxapp.NewWithdrawItem(s.d.Stores.InboxDeps()).Do(s.t.Context(), kernel.Principal{Owner: subjectOwner}, s.items[id])
	if err != nil {
		s.t.Fatal(err)
	}
}

// ClaimInputs names the plan's items by their inbox ids.
func (s *subject) ClaimInputs(ctx context.Context, w loopapp.Write, p loopdomain.ClaimPlan, contrib []wire.Node) (loopapp.Claimed, error) {
	items := make([]loopdomain.InputItem, len(p.Items))
	for i, it := range p.Items {
		items[i] = it
		items[i].ID = string(s.items[it.ID])
	}
	p.Items = items
	return s.Writes.ClaimInputs(ctx, w, p, contrib, nil)
}

// HoldExec gives e's exec key to another live process.
func (s *subject) HoldExec(e kernel.ExecID) {
	storetest.TakeOver(s.t, s.d.DB, kernel.ExecFenceKey(e), false)
}

// Asks counts the inbox questions of call k.
func (s *subject) Asks(k loopdomain.CallKey) int {
	qs, err := s.d.Stores.Inbox.CallQuestions(s.t.Context(), subjectRun, []string{loopdomain.CallID(k)})
	if err != nil {
		s.t.Fatal(err)
	}
	return len(qs)
}

// Enqueued lists the execs of the queued tools.await items; each item is
// keyed by its exec.
func (s *subject) Enqueued() []kernel.ExecID {
	ctx := s.t.Context()
	r, err := s.d.Work.Candidates(ctx, []workdomain.KindName{toolsapp.KindAwait}, time.Now().Add(time.Hour), 100)
	if err != nil {
		s.t.Fatal(err)
	}
	var out []kernel.ExecID
	for _, v := range append(r.Takeovers, r.Due...) {
		it, _, err := s.d.Work.Get(ctx, workapp.ItemRef{ID: v.ID})
		if err != nil {
			s.t.Fatal(err)
		}
		out = append(out, kernel.ExecID(it.Key()))
	}
	return out
}

// Chunks is what a follower reads from the run's stream now.
func (s *subject) Chunks() []chunk { return streamChunks(s.t, s.d, subjectExec, s.lease.Gen) }
