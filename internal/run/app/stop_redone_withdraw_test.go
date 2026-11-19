package app_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	runapp "github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/store"
)

// A stop whose Tx has already stopped the run here and is then rolled back
// (redone) leaves no record; the run's end still knows why it was stopped
// from its ctx's cause. Only the user's own stop withdraws the turn queued
// behind the run; the model's, a delete and a parent cascade keep it. When
// a stop is recorded after all, before the end, the record decides.
func TestRedoneStopWithdrawsOnlyForTheUser(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		redone   execdomain.CancelReason
		recorded execdomain.CancelReason
		withdraw bool
	}{
		{"user stop", execdomain.UserStop, "", true},
		{"model stop", execdomain.ModelStop, "", false},
		{"delete", execdomain.Deleted, "", false},
		{"parent cascade", execdomain.ParentCascade, "", false},
		{"recorded cascade after a user stop", execdomain.UserStop, execdomain.ParentCascade, false},
		{"recorded user stop after a model stop", execdomain.ModelStop, execdomain.UserStop, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			rigs(t, func(t *testing.T, r *rig) {
				w, in := claimed(t, r.fx, "1", time.Minute)
				open(t, r.fx, w)
				running(t, r.fx, w, false)
				exec := rootExec(t, r.fx, w)
				entered, release := make(chan struct{}), make(chan struct{})
				deps := r.attemptDeps()
				deps.Drive = func(ctx context.Context, _ loop.DriveInput) (loop.DriveResult, error) {
					close(entered)
					<-ctx.Done()
					<-release
					return loop.DriveResult{Kind: loop.Stopped}, nil
				}
				done := make(chan error, 1)
				go func() {
					res, err := runapp.NewAttempts(deps).RunAttempt(ctx, runapp.Attempt{Run: w.Ref.Run, Owner: owner,
						Exec: exec, Lease: in.Lease})
					if err == nil && res.Kind != runapp.ResultDone {
						err = errors.New("the attempt did not end the run: " + string(res.Kind))
					}
					done <- err
				}()
				<-entered
				err := r.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
					cmd := execapp.CancelCmd{Owner: owner, ID: exec, Reason: c.redone}
					if _, err := r.Exec.CancelIn(ctx, r.Exec.Unit(tx), cmd); err != nil {
						return err
					}
					return errRedo
				})
				if !errors.Is(err, errRedo) {
					t.Fatalf("first try = %v, want it rolled back", err)
				}
				if c.recorded != "" {
					stopFrom(t, r.fx, w, c.recorded)
				}
				close(release)
				if err := <-done; err != nil {
					t.Fatalf("RunAttempt: %v", err)
				}
				if st, o := runStatus(t, r.fx, w.Ref.Run); st != runapp.StatusEnded || o.Status != execdomain.Cancelled {
					t.Fatalf("run %s %+v, want stopped", st, o)
				}
				want, n := []inboxdomain.ItemKind{inboxdomain.Turn}, 0
				if c.withdraw {
					want, n = nil, 1
				}
				if k := pendingKinds(t, r.fx, w.Branch); !slices.Equal(k, want) {
					t.Fatalf("pending %v, want %v", k, want)
				}
				if got := withdrawnItems(t, r.fx, w.Branch); got != n {
					t.Fatalf("%d withdrawn items, want %d", got, n)
				}
				if c.withdraw {
					withdrawnOnce(t, r.fx, w)
				}
			})
		})
	}
}
