package app_test

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	runapp "github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/run/domain"
)

func TestSendAdmitsOneRunPerBranch(t *testing.T) {
	t.Parallel()
	rigs(t, func(t *testing.T, r *rig) {
		const n = 8
		b := r.idle(t, "1").Branch
		before := r.runCount(t)
		// Every first-pass Send reads the branch idle before any commits.
		var barrier sync.WaitGroup
		barrier.Add(n)
		var calls atomic.Int32
		r.resolve = func() {
			if calls.Add(1) <= n {
				barrier.Done()
				barrier.Wait()
			}
		}
		a := r.admission()
		outs := make([]runapp.AdmitOutput, n)
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				key := domain.AdmitKey(fmt.Sprintf("k%d", i))
				outs[i], errs[i] = a.Send(ctx, p1, runapp.SendInput{Branch: b, Key: key, Message: text("hi")})
			}()
		}
		wg.Wait()
		admitted := 0
		for i := range n {
			if errs[i] != nil {
				t.Fatalf("send %d: %v", i, errs[i])
			}
			if !outs[i].Queued {
				admitted++
			}
		}
		// The admitted run's message went into history, the rest
		// to the inbox.
		runs, inbox := r.runCount(t)-before, r.pendingTurns(t, b)
		if admitted != 1 || runs != 1 || inbox != n-1 {
			t.Fatalf("admitted %d, runs %d, inbox %d; want 1, 1, %d", admitted, runs, inbox, n-1)
		}
		if got := userTexts(t, r.fx, b); len(got) != 2 || got[1] != "hi" {
			t.Fatalf("history users %q, want the admitted message after the first", got)
		}
	})
}

func TestSend(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		setup   func(t *testing.T, r *rig, b kernel.BranchID)
		in      runapp.SendInput
		queued  bool
		replay  bool
		err     error
		deleted bool
	}{
		{"idle admits", nil, runapp.SendInput{Key: "k1", Message: text("a")}, false, false, nil, false},
		{"same key replays", sendKey("k1"), runapp.SendInput{Key: "k1", Message: text("k1")}, false, true, nil, false},
		{"same key other message", sendKey("k1"), runapp.SendInput{Key: "k1", Message: text("x")}, false, false, domain.ErrIdempotencyConflict, false},
		{"busy queues", sendKey("k1"), runapp.SendInput{Key: "k2", Message: text("b")}, true, false, nil, false},
		{"queued resend replays the receipt", sendKey("k1", "k2"), runapp.SendInput{Key: "k2", Message: text("k2")}, true, true, nil, false},
		{"deleted branch", nil, runapp.SendInput{Key: "k1", Message: text("a")}, false, false, wire.ErrBranchDeleted, true},
		{"queue on idle queues", nil, runapp.SendInput{Key: "k1", Message: text("a"), Queue: true}, true, false, nil, false},
		{"queue on busy queues", sendKey("k1"), runapp.SendInput{Key: "k2", Message: text("b"), Queue: true}, true, false, nil, false},
		{"queue on deleted branch", nil, runapp.SendInput{Key: "k1", Message: text("a"), Queue: true}, false, false, wire.ErrBranchDeleted, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oneRig(t, func(t *testing.T, r *rig) {
				b := r.idle(t, "1").Branch
				if tt.deleted {
					r.deleteBranch(t, b)
				}
				if tt.setup != nil {
					tt.setup(t, r, b)
				}
				before := r.runCount(t)
				tt.in.Branch = b
				out, err := r.admission().Send(ctx, p1, tt.in)
				if !errors.Is(err, tt.err) {
					t.Fatalf("err = %v, want %v", err, tt.err)
				}
				if err != nil {
					return
				}
				if out.Queued != tt.queued || out.Replayed != tt.replay {
					t.Fatalf("out = %+v", out)
				}
				created := r.runCount(t) - before
				if want := map[bool]int{true: 0, false: 1}[tt.queued || tt.replay]; created != want {
					t.Fatalf("created %d runs, want %d", created, want)
				}
				if !tt.queued {
					s := r.run(t, out.Run)
					if s.State != execdomain.StateLive || s.Kind != domain.KindUser || s.Lineage.Root != out.Run {
						t.Fatalf("run = %+v", s)
					}
				}
			})
		})
	}
}

// sendKey is a setup that sends each key to the branch.
func sendKey(keys ...string) func(t *testing.T, r *rig, b kernel.BranchID) {
	return func(t *testing.T, r *rig, b kernel.BranchID) {
		for _, k := range keys {
			r.send(t, b, k)
		}
	}
}

func TestAdmitRun(t *testing.T) {
	t.Parallel()
	oneRig(t, func(t *testing.T, r *rig) {
		src := r.idle(t, "1")
		a := r.admission()
		in := runapp.AdmitRunInput{Target: domain.NewTree(), Key: "n1", Message: text("hello")}
		before := r.runCount(t)
		out, err := a.AdmitRun(ctx, p1, in)
		if err != nil {
			t.Fatal(err)
		}
		if out.Tree == "" || out.Branch == "" || out.Tree == src.Tree || r.run(t, out.Run).Lineage.RootBranch != out.Branch {
			t.Fatalf("new tree out = %+v", out)
		}
		again, err := a.AdmitRun(ctx, p1, in)
		if err != nil || !again.Replayed || again.Branch != out.Branch || r.runCount(t)-before != 1 {
			t.Fatalf("resend must replay the same branch: %+v, %v", again, err)
		}
		fork, err := a.AdmitRun(ctx, p1, runapp.AdmitRunInput{Target: domain.Fork(src.Tree, lastNode(t, r, src.Branch)),
			Key: "f1", Message: text("x")})
		if err != nil || fork.Tree != src.Tree || fork.Branch == src.Branch {
			t.Fatalf("fork out = %+v, %v", fork, err)
		}
		_, err = a.AdmitRun(ctx, p1, runapp.AdmitRunInput{Target: domain.ExistingBranch(src.Branch), Key: "e1"})
		if !errors.Is(err, domain.ErrInvalidRun) {
			t.Fatalf("existing target: err = %v", err)
		}
	})
}

// Queue on a new tree mints the tree and branch and queues the message
// there, with no run; only a new tree can be queued.
func TestAdmitRunQueue(t *testing.T) {
	t.Parallel()
	oneRig(t, func(t *testing.T, r *rig) {
		src := r.idle(t, "1")
		a := r.admission()
		before := r.runCount(t)
		out, err := a.AdmitRun(ctx, p1, runapp.AdmitRunInput{Target: domain.NewTree(), Key: "q1", Message: text("later"), Queue: true})
		if err != nil {
			t.Fatal(err)
		}
		if !out.Queued || out.Run != "" || out.Tree == "" || out.Branch == "" || r.runCount(t) != before {
			t.Fatalf("queued new tree out = %+v, runs %d", out, r.runCount(t)-before)
		}
		// The plan's owner is the queued tree's: the branch is p1's.
		if v, err := r.Conversation.BranchRows(ctx, owner, out.Branch); err != nil || r.pendingTurns(t, out.Branch) != 1 {
			t.Fatalf("queued branch rows %+v, %v; pending %d", v, err, r.pendingTurns(t, out.Branch))
		}
		_, err = a.AdmitRun(ctx, p1, runapp.AdmitRunInput{Target: domain.Fork(src.Tree, lastNode(t, r, src.Branch)),
			Key: "q2", Message: text("x"), Queue: true})
		if !errors.Is(err, domain.ErrInvalidRun) {
			t.Fatalf("queued fork: err = %v", err)
		}
	})
}

// lastNode is the id of b's last visible node.
func lastNode(t *testing.T, r *rig, b kernel.BranchID) kernel.NodeID {
	t.Helper()
	h, err := r.Conversation.BranchRows(ctx, owner, b)
	if err != nil || len(h.Rows) == 0 {
		t.Fatalf("rows %+v, %v", h.Rows, err)
	}
	return h.Rows[len(h.Rows)-1].Node.ID
}
