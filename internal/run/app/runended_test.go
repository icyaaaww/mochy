package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/store"
)

// The run end Tx calls every registered "run ended" reaction once, in
// order, with the run's identities and the model its config ran, in that
// Tx. A failing reaction rolls the whole end back; a replayed end calls
// none.
func TestRunEndedReactions(t *testing.T) {
	t.Parallel()
	one(t, func(t *testing.T, d fx) {
		w, in := claimed(t, d, "1", time.Minute)
		var calls []string
		var got []rundomain.RunEnded
		var fail error
		record := func(name string) runapp.OnRunEnded {
			return func(_ context.Context, tx store.Tx, e rundomain.RunEnded) error {
				if tx == nil {
					t.Error("reaction without the run end Tx")
				}
				calls, got = append(calls, name), append(got, e)
				return fail
			}
		}
		d.RunEnded = []runapp.OnRunEnded{record("a"), record("b")}

		fail = errors.New("boom")
		err := d.EndRun(ctx, endPlan(t, d, w.Ref.Run, in.Lease, rundomain.Completed()))
		if !errors.Is(err, fail) {
			t.Fatalf("Commit with a failing reaction = %v, want it", err)
		}
		if r, _ := d.Runs.Get(ctx, w.Ref.Run); r.Ended() {
			t.Fatal("a failing reaction left the run ended")
		}

		fail, calls, got = nil, nil, nil
		p := endPlan(t, d, w.Ref.Run, in.Lease, rundomain.Completed())
		body, err := agentapp.EncodeRunConfig(agentdomain.RunConfig{Model: "m1", Mode: agentdomain.ModeAgent}, nil)
		if err != nil {
			t.Fatal(err)
		}
		p.Run.Config.Body = body
		if err := d.EndRun(ctx, p); err != nil {
			t.Fatal(err)
		}
		if len(calls) != 2 || calls[0] != "a" || calls[1] != "b" {
			t.Fatalf("reactions ran %v, want a then b", calls)
		}
		want := rundomain.RunEnded{Run: w.Ref.Run, Owner: owner, Branch: w.Branch, Kind: rundomain.KindUser, Succeeded: true}
		if got[0] != want {
			t.Fatalf("reaction got %+v, want %+v", got[0], want)
		}

		calls = nil
		if err := d.EndRun(ctx, p); err != nil {
			t.Fatal(err)
		}
		if len(calls) != 0 {
			t.Fatalf("a replayed end ran %v", calls)
		}
	})
}

func TestRunEndedSucceededReflectsOutcome(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		outcome   execdomain.Outcome
		succeeded bool
	}{
		{"completed", rundomain.Completed(), true},
		{"failed", rundomain.Failed(runevent.FailureInternal), false},
		{"stopped", rundomain.Stopped(), false},
		{"timed_out", rundomain.TimedOut(), false},
		{"budget_exhausted", rundomain.BudgetExhausted(), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			one(t, func(t *testing.T, d fx) {
				w, in := claimed(t, d, "1", time.Minute)
				var got rundomain.RunEnded
				var called bool
				d.RunEnded = []runapp.OnRunEnded{func(_ context.Context, _ store.Tx, e rundomain.RunEnded) error {
					got, called = e, true
					return nil
				}}
				p := endPlan(t, d, w.Ref.Run, in.Lease, tc.outcome)
				if err := d.EndRun(ctx, p); err != nil {
					t.Fatal(err)
				}
				if !called {
					t.Fatal("RunEnded reaction not called")
				}
				if got.Succeeded != tc.succeeded {
					t.Fatalf("Succeeded = %v, want %v (event=%+v)", got.Succeeded, tc.succeeded, got)
				}
			})
		})
	}
}

// A delegated child ends even with a versionless snapshot. Only that
// child should report an unreadable config to run-ended reactions.
func TestDelegatedRunConfigAtEnd(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		for _, tc := range []struct {
			name       string
			unreadable bool
		}{{"valid", false}, {"versionless", true}} {
			w, in := claimed(t, d, "parent-"+tc.name, time.Minute)
			child := delegate(t, d, &level{w: w, in: in}, tc.name)
			p := endPlan(t, d, child.w.Ref.Run, child.in.Lease, rundomain.Completed())
			if tc.unreadable {
				p.Run.Config.Body = []byte("{}")
			}
			var got rundomain.RunEnded
			d.RunEnded = []runapp.OnRunEnded{func(_ context.Context, tx store.Tx, e rundomain.RunEnded) error {
				tx.OnCommit(func() { got = e })
				return nil
			}}
			if err := d.EndRun(t.Context(), p); err != nil {
				t.Fatal(err)
			}
			if got.Run != child.w.Ref.Run || !got.Succeeded || got.ConfigUnreadable != tc.unreadable {
				t.Fatalf("%s child end: %+v", tc.name, got)
			}
		}
	})
}
