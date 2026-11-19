package loop

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/mochyai/mochy/internal/inject"
	"github.com/mochyai/mochy/internal/msg/wire"
	domain "github.com/mochyai/mochy/internal/run/domain/loop"
)

// boundary runs the steps that need no model call (Dispatch, Claim) and
// returns the first step that does, or one that ends the agent.
func (a *attempt) boundary(ctx context.Context) (domain.Step, error) {
	for {
		if ctx.Err() != nil {
			return domain.Step{}, context.Cause(ctx)
		}
		select {
		case <-a.in.Drain:
			return domain.Step{}, ErrYield
		default:
		}
		pending, err := a.pending(ctx)
		if err != nil {
			return domain.Step{}, fmt.Errorf("pending inputs: %w", err)
		}
		a.mu.Lock()
		s := domain.NextStep(a.view, domain.StepInput{Pending: pending, Dispatched: a.dispatched,
			LastStop: a.lastStop, LastFinish: a.lastFinish, EmptyTurn: a.emptyTurn, Injected: a.injected && len(a.lead) == 0,
			Overflow: a.overflow})
		if s.Kind == domain.StepDispatch {
			err = a.prepare(ctx, s.Calls)
		}
		a.mu.Unlock()
		switch {
		case err != nil:
			return domain.Step{}, err
		case s.Kind == domain.StepDispatch:
			err = a.runAll(ctx, s.Calls)
		case s.Kind == domain.StepClaim:
			err = a.claim(ctx, s.Claim)
		case s.Kind == domain.StepCall:
			if err = a.noticeFiles(ctx); err == nil {
				return s, nil
			}
		default:
			return s, nil
		}
		if err != nil && !errors.Is(err, ErrInputsChanged) {
			return domain.Step{}, err
		}
	}
}

// runAll dispatches calls in parallel, as eino does a round's; results
// commit one at a time, and the calls that may ask take turns (queueAsks).
func (a *attempt) runAll(ctx context.Context, keys []domain.CallKey) error {
	var wg sync.WaitGroup
	errs := make([]error, len(keys))
	for i, k := range keys {
		wg.Go(func() {
			_, errs[i] = a.runCall(ctx, k)
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// claim appends the pending inputs and the run's lead in one Tx; with
// neither there is nothing to write. The injectors are consulted once, at
// the run's first boundary: a claim retried after ErrInputsChanged reuses
// their nodes, and boundary keeps claiming until the lead is committed. A
// lead only ever opens the run, so once the run has started it is dropped.
func (a *attempt) claim(ctx context.Context, p domain.ClaimPlan) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if p.First && !a.injected {
		a.lead, a.injected = a.contribute(ctx), true
	}
	if !p.First {
		a.lead = nil
	}
	if len(p.Items) == 0 && len(a.lead) == 0 {
		return nil
	}
	got, err := a.d.w.ClaimInputs(ctx, a.write(), p, a.lead)
	if err != nil {
		return fmt.Errorf("claim inputs: %w", err)
	}
	a.head, a.lead = got.Head, nil
	for _, n := range got.Nodes {
		if err := a.apply(n, nil); err != nil {
			return err
		}
	}
	return nil
}

// wireNodes is the attempt's committed path as contributors read it.
func (a *attempt) wireNodes() []wire.Node {
	out := make([]wire.Node, len(a.nodes))
	for i := range a.nodes {
		out[i] = a.nodes[i].Node
	}
	return out
}

// instructions asks every instructor for the attempt's system text. One
// that fails is skipped; the attempt runs without its text.
func (a *attempt) instructions(ctx context.Context) []string {
	req := inject.Req{Owner: a.spec.Owner, Tree: a.spec.Tree, Branch: a.spec.Branch, Run: a.spec.Run, RunExec: a.spec.Exec,
		FirstOfRun: a.view.Committed == 0, Tools: slices.Sorted(maps.Keys(a.box.Traits))}
	var out []string
	for _, in := range a.d.instr {
		s, err := in.Instructions(ctx, req)
		if err != nil {
			a.d.log.WarnContext(ctx, "instructor failed; skipped", "run", a.spec.Run, "err", err)
			continue
		}
		out = append(out, s...)
	}
	return out
}

// contribute asks every injector for the run's lead. A contributor that
// fails is skipped; the claim must not wait on it. A contribution belongs
// to the run, which alone is shown it. Caller holds mu.
func (a *attempt) contribute(ctx context.Context) []wire.Node {
	req := inject.Req{Owner: a.spec.Owner, Tree: a.spec.Tree, Branch: a.spec.Branch, Run: a.spec.Run, RunExec: a.spec.Exec,
		FirstOfRun: true, Tools: slices.Sorted(maps.Keys(a.box.Traits)), Nodes: a.wireNodes()}
	var contrib []wire.Node
	for _, c := range a.d.contrib {
		ns, err := c.Contribute(ctx, req)
		if err != nil {
			a.d.log.WarnContext(ctx, "contributor failed; skipped", "run", a.spec.Run, "err", err)
			continue
		}
		for _, n := range ns {
			if n.ID == "" {
				n.ID = a.d.newNode()
			}
			n.Origin.Run = a.spec.Run
			contrib = append(contrib, n)
		}
	}
	return contrib
}
