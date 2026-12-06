package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	loopdomain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// follower is a live reader that, the moment frame name is visible on the
// LiveHub, reads the committed rows that frame announces. The probe runs
// at the end of the composite Tx, right before its commit: the latest
// moment a frame published inside the Tx is visible ahead of its rows.
type follower struct {
	store.DB
	d     fx
	exec  kernel.ExecID
	name  string
	query string
	arg   string

	armed bool
	saw   bool // the frame was visible before the commit
	rows  int  // committed rows the reader found then
}

func (f *follower) InTx(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error, opts ...store.TxOption) error {
	if !f.armed {
		return f.DB.InTx(ctx, fn, opts...)
	}
	f.armed = false
	return f.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := fn(ctx, tx); err != nil {
			return err
		}
		if f.saw = f.visible(); f.saw {
			f.rows = f.count()
		}
		return nil
	})
}

// visible reports whether the LiveHub shows frame f.name for f.exec.
func (f *follower) visible() bool {
	cs := f.d.Exec.Hub().After(f.exec, kernel.Cursor{})
	return hasFrame(cs, f.name)
}

// count reads f.query in its own read snapshot, as GET /questions does.
func (f *follower) count() int {
	n := -1
	err := f.DB.Read(context.Background(), func(_ context.Context, rh store.Snapshot) error {
		q := query.Of(rh)

		return q.QueryRow(f.query, f.arg).Scan(&n)
	})
	if err != nil {
		return -1
	}
	return n
}

func hasFrame(cs []execdomain.Chunk, name string) bool {
	for _, c := range cs {
		var ev runevent.Event
		if c.Kind == execdomain.ChunkData && json.Unmarshal(c.Payload, &ev) == nil && ev.Name == name {
			return true
		}
	}
	return false
}

// check fails when f's reader saw the frame before the rows it announces,
// and when the frame is not live right after the commit.
func (f *follower) check(t *testing.T) {
	t.Helper()
	if f.armed {
		t.Fatal("the composite Tx did not run")
	}
	if f.saw && f.rows < 1 {
		t.Fatalf("%s live before its row committed: the reader found %d rows", f.name, f.rows)
	}
	if !f.visible() {
		t.Fatalf("%s not live after the commit", f.name)
	}
}

// 4c-order (difftest s8-ask-answer): a follower that sees the pending
// ask_user_question frame finds the question committed.
func TestAskFrameLiveOnlyAfterQuestionCommits(t *testing.T) {
	t.Parallel()
	one(t, func(t *testing.T, d fx) {
		d.Away = inboxdomain.AwayPolicy{AwayTimeout: 30 * time.Second}
		w := write(t, d, "1")
		rs := adopted(t, d, &w, 2)
		rs[0].Effect, rs[0].Node = loopapp.EffectEnd, result(w, rs[0], "done", false)
		askQuestion(t, w, rs)
		f := &follower{DB: d.DB, d: d, exec: rootExec(t, d, w), name: runevent.AskUserQuestionName,
			query: `SELECT COUNT(*) FROM inbox_questions WHERE run_id = ?`, arg: string(w.Ref.Run), armed: true}
		d.Tx = f
		if _, err := writes(d).RecordResults(ctx, w, rs); err != nil {
			t.Fatal(err)
		}
		f.check(t)
	})
}

// 4c-order: a follower that sees inbox_delivered finds the item claimed.
func TestDeliveredFrameLiveOnlyAfterClaimCommits(t *testing.T) {
	t.Parallel()
	one(t, func(t *testing.T, d fx) {
		w := write(t, d, "1")
		open(t, d, w)
		first, err := writes(d).ClaimInputs(ctx, w, loopdomain.ClaimPlan{Items: pending(t, d, w.Branch, inboxdomain.RoundBoundary)}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		w.Expected = first.Head
		q, err := d.Stores.Admit(ctx, queueOnly(w.Branch, w.Tree, "k-q", "h", "and this"))
		if err != nil || !q.Queued {
			t.Fatalf("queue = %+v, %v", q, err)
		}
		items := pending(t, d, w.Branch, inboxdomain.RoundBoundary)
		f := &follower{DB: d.DB, d: d, exec: rootExec(t, d, w), name: runevent.InboxDeliveredName,
			query: `SELECT COUNT(*) FROM inbox_items WHERE id = ? AND state = 'claimed'`, arg: string(q.Item), armed: true}
		d.Tx = f
		if _, err := writes(d).ClaimInputs(ctx, w, loopdomain.ClaimPlan{Items: items}, nil, nil); err != nil {
			t.Fatal(err)
		}
		f.check(t)
	})
}

// 4c-order on the failure path: a RecordResults that rolls back for good
// takes its ask frame with it, and the next cut neither writes nor shows it.
func TestAskFrameDroppedWithRolledBackResults(t *testing.T) {
	t.Parallel()
	one(t, func(t *testing.T, d fx) {
		d.Away = inboxdomain.AwayPolicy{AwayTimeout: 30 * time.Second}
		w := write(t, d, "1")
		rs := adopted(t, d, &w, 2)
		rs[0].Effect, rs[0].Node = loopapp.EffectEnd, result(w, rs[0], "done", false)
		askQuestion(t, w, rs)
		failing := d
		failing.Tx = rollbackDB{d.DB}
		if _, err := writes(failing).RecordResults(ctx, w, rs); !errors.Is(err, errInjected) {
			t.Fatalf("RecordResults = %v, want the injected failure", err)
		}
		if err := writes(d).FlushStream(ctx, w); err != nil {
			t.Fatal(err)
		}
		if hasFrame(chunks(t, d, w), runevent.AskUserQuestionName) {
			t.Fatal("rolled-back ask frame written by the next cut")
		}
		cs := d.Exec.Hub().After(rootExec(t, d, w), kernel.Cursor{})
		if hasFrame(cs, runevent.AskUserQuestionName) {
			t.Fatal("rolled-back ask frame live")
		}
	})
}
