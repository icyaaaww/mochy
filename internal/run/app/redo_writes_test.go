package app_test

import (
	"context"
	"maps"
	"testing"
	"time"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loop "github.com/mochyai/mochy/internal/run/app/loop"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/tool"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// redoCase sets a rig up with the plain context and then makes the call
// under test with ctx, which is the one whose COMMITs fail once. Its own
// assertions are those of the call's effects: they hold whether or not a
// commit was redone.
type redoCase func(t *testing.T, r *rig, ctx context.Context)

// A transaction body runs twice when its COMMIT is redone, but its effects
// belong to one commit: the same call on two fresh stores, one with every
// COMMIT failing retryable once, leaves the same count in every table a run
// can write (tableRows), the activity entries among them.
func TestRedoneWriteLeavesTheRowsOfACleanOne(t *testing.T) {
	t.Parallel()
	for name, call := range redoCases() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := &storetest.CommitFault{}
			matrix.Fresh(t, migrations, func(t *testing.T, fresh func(*testing.T) store.DB) {
				rows := func(redo bool) map[string]int {
					db := fresh(t)
					ctx, failed := t.Context(), f.Failed()
					if redo {
						ctx = f.Every(ctx)
					}
					call(t, newRig(t, newDepsAs(t, db, nil)), ctx)
					if redo && f.Failed() == failed {
						t.Fatal("no commit was redone")
					}
					return tableRows(t, db)
				}
				if clean, redone := rows(false), rows(true); !maps.Equal(clean, redone) {
					t.Fatalf("a clean call left %v, a redone one %v", clean, redone)
				}
			}, matrix.Fault(f))
		})
	}
}

func redoCases() map[string]redoCase {
	cases := map[string]redoCase{
		"round": func(t *testing.T, r *rig, ctx context.Context) {
			w := write(t, r.fx, "1")
			open(t, r.fx, w)
			res, err := writes(r.fx).CommitRound(ctx, w, assistant(w, "answer"))
			got := res.Head
			if err != nil || got != w.Expected+1 {
				t.Fatalf("round head %d, %v", got, err)
			}
			if h := head(t, r.fx, w.Branch); h != got {
				t.Fatalf("stored head %d, returned %d", h, got)
			}
		},
		"tool result": func(t *testing.T, r *rig, ctx context.Context) {
			w := write(t, r.fx, "1")
			rs := adopted(t, r.fx, &w, 1)
			rs[0].Effect, rs[0].Node = loop.EffectEnd, result(w, rs[0], "done", false)
			h, err := writes(r.fx).RecordResults(ctx, w, rs)
			if err != nil || h.Head != w.Expected+1 {
				t.Fatalf("result head %d, %v", h.Head, err)
			}
			if e := execution(t, r.fx, rs[0].Exec); !e.IsEnded() || e.Outcome().Status != execdomain.Completed {
				t.Fatalf("tool end %+v", e)
			}
		},
		"question": func(t *testing.T, r *rig, ctx context.Context) {
			w := write(t, r.fx, "1")
			rs := adopted(t, r.fx, &w, 2)
			askQuestion(t, w, rs)
			if _, err := writes(r.fx).RecordResults(ctx, w, rs[1:]); err != nil {
				t.Fatal(err)
			}
			q, ok := question(t, r.fx, w, rs[1])
			if !ok || !concluded(t, r.fx, q).Pending() {
				t.Fatal("question not pending")
			}
			if evs := askEvents(t, chunks(t, r.fx, w)); len(evs) != 1 {
				t.Fatalf("question shown %d times", len(evs))
			}
		},
		"background": func(t *testing.T, r *rig, ctx context.Context) {
			w := write(t, r.fx, "1")
			rs := adopted(t, r.fx, &w, 1)
			rs[0].Effect, rs[0].Node = loop.EffectBackground, result(w, rs[0], "background", false)
			rs[0].Deferred = &tool.Deferred{Kind: tool.DeferBackground, Exec: rs[0].Exec, Pos: rs[0].Key.Pos(), Handle: []byte("handle")}
			h, err := writes(r.fx).RecordResults(ctx, w, rs)
			if err != nil || h.Head != w.Expected+1 {
				t.Fatalf("background head %d, %v", h.Head, err)
			}
			it, _, err := r.Work.Get(t.Context(), workapp.RefKey(toolsapp.KindAwait, workdomain.DedupeKey(rs[0].Exec)))
			if err != nil || it.State() != workdomain.Scheduled {
				t.Fatalf("await item %+v, %v", it, err)
			}
			if e := execution(t, r.fx, rs[0].Exec); e.Delivery() != execdomain.Background {
				t.Fatalf("delivery %s", e.Delivery())
			}
		},
		"run end": func(t *testing.T, r *rig, ctx context.Context) {
			w, in := claimed(t, r.fx, "1", time.Minute)
			open(t, r.fx, w)
			if err := r.EndRun(ctx, endPlan(t, r.fx, w.Ref.Run, in.Lease, rundomain.Completed())); err != nil {
				t.Fatal(err)
			}
			if n := count(chunks(t, r.fx, w), execdomain.ChunkSeal); n != 1 {
				t.Fatalf("seals %d", n)
			}
			if v := listed(t, r.fx, w.Branch); v.ActiveRun != nil {
				t.Fatalf("ended run remains active: %+v", v)
			}
			if itemOf(t, r.fx, in).State != workdomain.Succeeded {
				t.Fatal("ended run left work running")
			}
		},
		"delete": func(t *testing.T, r *rig, ctx context.Context) {
			w, _ := claimed(t, r.fx, "1", time.Minute)
			open(t, r.fx, w)
			if _, err := deleteBranch(r.fx).Do(ctx, owner, w.Branch); err != nil {
				t.Fatal(err)
			}
			st, err := r.Stores.Conversation.Status(t.Context(), w.Branch)
			if err != nil || !st.Deleted {
				t.Fatalf("branch %+v, %v", st, err)
			}
			if ns := notices(t, r.fx, w.Branch); len(ns) != 0 {
				t.Fatalf("deleted branch has %d notices", len(ns))
			}
		},
		"await": func(t *testing.T, r *rig, ctx context.Context) {
			w, exec, in := awaiting(t, r.fx)
			if err := awaitJob(r.Stores, execapp.NewToolExecs(r.Exec), returns("complete", false), r.Exec).Run(ctx, awaitPayloadOf(w, exec), in.Lease, nil); err != nil {
				t.Fatal(err)
			}
			ns := notices(t, r.fx, w.Branch)
			if len(ns) != 1 || ns[0].Content().Text != "complete" {
				t.Fatalf("notices %+v", ns)
			}
			if e := execution(t, r.fx, exec); e.State() != execdomain.StateDelivered {
				t.Fatalf("end %s", e.State())
			}
		},
		"answer":  func(t *testing.T, r *rig, ctx context.Context) { settleQuestion(t, r, ctx, false) },
		"timeout": func(t *testing.T, r *rig, ctx context.Context) { settleQuestion(t, r, ctx, true) },
		"park admission": func(t *testing.T, r *rig, ctx context.Context) {
			w := answered(t, r.fx, "1")
			park := delegationPark(t, w.Ref.Run, "c1", "c2", "c3")
			r.drive = func(loop.DriveInput) (loop.DriveResult, error) { return park, nil }
			out, err := r.attempts().RunAttempt(ctx, runapp.Attempt{Run: w.Ref.Run, Lease: w.Ref.Lease})
			if err != nil || out.Kind != runapp.ResultWait || r.runCount(t) != 4 {
				t.Fatalf("park %+v, %v, runs %d", out, err, r.runCount(t))
			}
			for _, del := range park.Outcome.Delegations {
				if e := execution(t, r.fx, del.Exec); e.Parent() != w.Exec || e.Delivery() != execdomain.Foreground {
					t.Fatalf("child %+v", e)
				}
			}
		},
		"send-now on a question": func(t *testing.T, r *rig, ctx context.Context) {
			w, _, result := parked(t, r.fx)
			q, _ := question(t, r.fx, w, result)
			gen := attemptItem(t, r.fx, w.Ref.Run).WaitGen
			sendNowOnce(t, r, ctx, w, gen)
			if concluded(t, r.fx, q).Kind != inboxdomain.OutcomeSuperseded {
				t.Fatal("question not superseded")
			}
		},
		"send-now on a delegation": func(t *testing.T, r *rig, ctx context.Context) {
			w := answered(t, r.fx, "1")
			park := delegationPark(t, w.Ref.Run, "c1")
			r.drive = func(loop.DriveInput) (loop.DriveResult, error) { return park, nil }
			r.attempt(t, runapp.Attempt{Run: w.Ref.Run, Lease: w.Ref.Lease})
			gen := attemptItem(t, r.fx, w.Ref.Run).WaitGen
			sendNowOnce(t, r, ctx, w, gen)
			if execution(t, r.fx, park.Outcome.Delegations[0].Exec).Delivery() != execdomain.Background {
				t.Fatal("child not backgrounded")
			}
		},
	}
	for name, prepare := range admissionCalls() {
		cases["admit "+name] = func(t *testing.T, r *rig, ctx context.Context) {
			if _, err := prepare(t, r)(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	return cases
}

// settleQuestion answers (or times out) the first of two pending questions
// of a run and checks it is concluded once and wakes its parked run once.
func settleQuestion(t *testing.T, r *rig, ctx context.Context, timeout bool) {
	t.Helper()
	clock, w, q, _ := askTwo(t, &r.fx)
	gen := attemptItem(t, r.fx, w.Ref.Run).WaitGen
	want := inboxdomain.OutcomeAnswered
	if timeout {
		clock.AdvanceTo(q.Deadline(inboxdomain.NewPresence(q.PresenceKey())))
		if err := questions(r.fx).TimeOut(ctx, q.ID()); err != nil {
			t.Fatal(err)
		}
		want = inboxdomain.OutcomeTimedOut
	} else if _, err := questions(r.fx).Answer(ctx, p1, q.ID(), pickDB("Postgres")); err != nil {
		t.Fatal(err)
	}
	if got := concluded(t, r.fx, q); got.Kind != want {
		t.Fatalf("outcome %+v, want %s", got, want)
	}
	if got := attemptItem(t, r.fx, w.Ref.Run).WaitGen; got != gen+1 {
		t.Fatalf("wait generation %d -> %d, want one wake", gen, got)
	}
}

// sendNowOnce sends a send-now Turn to w's parked run, which takes it as
// its one pending turn and wakes the run once.
func sendNowOnce(t *testing.T, r *rig, ctx context.Context, w loop.Write, gen workdomain.WaitGen) {
	t.Helper()
	out, err := r.sendNow().Do(ctx, p1, runapp.SendInput{Branch: w.Branch, Key: "now", Message: text("new direction")})
	if err != nil || !out.Queued || out.Run != w.Ref.Run {
		t.Fatalf("send now %+v, %v", out, err)
	}
	if n := r.pendingTurns(t, w.Branch); n != 1 {
		t.Fatalf("pending turns %d", n)
	}
	if got := attemptItem(t, r.fx, w.Ref.Run).WaitGen; got != gen+1 {
		t.Fatalf("wait generation %d -> %d", gen, got)
	}
}
