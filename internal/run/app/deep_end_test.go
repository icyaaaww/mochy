package app_test

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loop "github.com/mochyai/mochy/internal/run/app/loop"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store/storetest"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

func TestDeepTreeConcurrentEnds(t *testing.T) {
	var redos storetest.Redos
	procs := pgProcesses(t, 4, &redos)
	r := procs[0]
	w, in := claimed(t, r.fx, "root", time.Minute)
	open(t, r.fx, w)
	levels := [][]level{{{w: w, in: in}}}
	for depth := range 3 {
		var children []level
		for i, parent := range levels[depth] {
			parent.w.Expected = mustRound(t, r.fx, parent.w, fmt.Sprintf("parent-%d-%d", depth, i))
			park := delegationPark(t, parent.w.Ref.Run, "a", "b", "c", "d", "e")
			r.drive = func(loop.DriveInput) (loop.DriveResult, error) { return park, nil }
			if out := r.attempt(t, runapp.Attempt{Run: parent.w.Ref.Run, Lease: parent.in.Lease}); out.Kind != runapp.ResultWait {
				t.Fatalf("park %+v", out)
			}
			for _, d := range park.Outcome.Delegations {
				id := kernel.RunOf(d.Exec)
				ci := claim(t, r.fx, id, time.Minute)
				cw := runWrite(t, r.fx, id, ci.Lease)
				open(t, r.fx, cw)
				children = append(children, level{w: cw, in: ci})
			}
		}
		levels = append(levels, children)
	}
	gens := make([]workdomain.WaitGen, len(levels[2]))
	for i, p := range levels[2] {
		gens[i] = attemptItem(t, r.fx, p.w.Ref.Run).WaitGen
	}
	root := levels[0][0]
	rootPlan := endPlan(t, r.fx, root.w.Ref.Run, root.in.Lease, rundomain.Stopped())
	errs := make([]error, len(levels[3])+1)
	var wg sync.WaitGroup
	wg.Go(func() {
		_, errs[0] = procs[1].Exec.Cancel(t.Context(), execapp.CancelCmd{Owner: owner, ID: root.w.Exec, Reason: execdomain.UserStop})
		if errs[0] == nil {
			errs[0] = r.EndRun(t.Context(), rootPlan)
		}
	})
	for i, leaf := range levels[3] {
		p := endPlan(t, r.fx, leaf.w.Ref.Run, leaf.in.Lease, rundomain.Completed())
		wg.Go(func() {
			errs[i+1] = r.EndRun(t.Context(), p)
			if errors.Is(errs[i+1], runapp.ErrCanceled) {
				p.Outcome = rundomain.Stopped()
				errs[i+1] = r.EndRun(t.Context(), p)
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	for i, p := range levels[2] {
		if got := attemptItem(t, r.fx, p.w.Ref.Run).WaitGen; got != gens[i]+5 {
			t.Fatalf("parent %s wake generation %d -> %d", p.w.Ref.Run, gens[i], got)
		}
	}
	for depth := 1; depth < 3; depth++ {
		for _, p := range levels[depth] {
			if err := r.EndRun(t.Context(), endPlan(t, r.fx, p.w.Ref.Run, p.in.Lease, rundomain.Stopped())); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, ls := range levels {
		for _, p := range ls {
			if !r.run(t, p.w.Ref.Run).Ended() || count(chunks(t, r.fx, p.w), execdomain.ChunkSeal) != 1 {
				t.Fatalf("run %s did not end with one seal", p.w.Ref.Run)
			}
		}
	}
	if redos.Counts().Deadlock != 0 {
		t.Fatalf("deadlocks %+v", redos.Counts())
	}
}

func mustRound(t *testing.T, d fx, w loop.Write, id string) kernel.Seq {
	t.Helper()
	res, err := writes(d).CommitRound(t.Context(), w, assistant(w, id))
	if err != nil {
		t.Fatal(err)
	}
	return res.Head
}
