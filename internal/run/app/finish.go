package app

import (
	"context"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	loop "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/run/domain"
	ldomain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/tool"
)

// Drive is loop.Driver's Drive: one attempt of the agent loop. It never
// writes run state nor admits delegations.
type Drive func(ctx context.Context, in loop.DriveInput) (loop.DriveResult, error)

// driveIn is the loop's input for one attempt of r under lease: the run's
// frozen config field by field, with the facts its run drives with
// (drivenBy), and its lineage, pushed down so the loop never reads the run
// back.
func (u *Attempts) driveIn(ctx context.Context, r domain.Record, lease kernel.LeaseRef, canceled bool, auto []kernel.ExecID) (loop.DriveInput, error) {
	cfg, err := agentapp.DecodeRunConfig(r.Config.Body)
	if err != nil {
		return loop.DriveInput{}, err
	}
	if cfg, err = drivenBy(ctx, u.models, r.Owner, cfg); err != nil {
		return loop.DriveInput{}, err
	}
	caps := cfg.ModelFacts.Capabilities()
	var imgParams kernel.ImageParams
	if cfg.ImageParams != nil {
		imgParams = *cfg.ImageParams
	}
	lin := r.Lineage
	props := domain.RunProps(r.Kind, cfg)
	spec := loop.AttemptSpec{Run: r.ID, Exec: r.Exec(), Owner: r.Owner, Tree: r.Tree, Branch: r.Branch,
		Kind: string(r.Kind), Hidden: props.Hidden,
		SourceKind: string(props.Source.Kind), SourceID: string(props.Source.ID),
		CompactOnly: r.Kind == domain.KindCompact,
		Isolated:    cfg.EffectiveDefaultLockEnv(),
		RootRun:     lin.Root, RootBranch: lin.RootBranch, AdmitKey: string(r.AdmitKey), AdmittedAt: r.AdmittedAt,
		Lease: lease, Canceled: canceled,
		AllowHistoricalAnchor: r.Kind == domain.KindRegenerate || r.Kind == domain.KindContinue,
		AutoBackground:        auto,
		Config: loop.AttemptConfig{Agent: string(cfg.Source.ID), Mode: string(cfg.Mode),
			Model: string(cfg.Model), ModelKey: cfg.ModelKey(), ModelName: cfg.ModelName(),
			Thinking: cfg.Thinking, Instructions: cfg.Instructions,
			ModelInstructions: cfg.ModelFacts.Instructions,
			ImageParams:       imgParams, Caps: caps,
			CompactionThreshold: cfg.ModelFacts.CompactionThreshold,
			Selection:           agentapp.SelectionOf(cfg), MemorySections: cfg.MemorySections,
			FgWindow: r.Config.FgWindow}}
	if lin.Parent != nil {
		spec.ParentRun = *lin.Parent
	}
	return loop.DriveInput{Spec: spec, Drain: u.drain}, nil
}

type finishKind int

const (
	finishEnd finishKind = iota
	finishPark
	finishRetry
)

// finishPlan is End(end), Park(delegations) or Retry.
type finishPlan struct {
	kind        finishKind
	end         ending
	delegations []DelegationCall
}

// ending is the outcome a run ends with and, for a round cut short that
// failed it, the provider's finish reason; stop is how a failure stopped
// the run on its channels; stoppedBy is the reason of the stop that
// reached the attempt, read off its ctx (endRun).
type ending struct {
	outcome      execdomain.Outcome
	finishReason string
	stop         *wire.RunStop
	stoppedBy    execdomain.CancelReason
}

// finish rules on how the loop returned. A yield retries; a lost fence is
// store.ErrLeaseLost, which RunAttempt turns into a lost attempt; past
// those a committed cancellation wins over every outcome. A park waits on
// the item; only the delegations it deferred are admitted. A failure keeps
// the loop's text, which its retries and run_stopped showed (old
// RunErrorText): every RUN_ERROR of the run shows the same.
func finish(r loop.DriveResult, canceled bool) (finishPlan, error) {
	switch {
	case r.Kind == loop.Yielded:
		return finishPlan{kind: finishRetry}, nil
	case r.Kind == loop.LeaseLost:
		return finishPlan{}, store.ErrLeaseLost
	case canceled || r.Kind == loop.Stopped:
		return endWith(domain.Stopped(), ""), nil
	case r.Kind == loop.Parked:
		return finishPlan{kind: finishPark, delegations: delegationCalls(r.Outcome)}, nil
	}
	switch r.Outcome.Kind {
	case ldomain.OutcomeDone:
		return endWith(domain.Completed(), ""), nil
	case ldomain.OutcomeBudgetExhausted:
		return endWith(domain.BudgetExhausted(), ""), nil
	case ldomain.OutcomeCancelled:
		return endWith(domain.Stopped(), ""), nil
	}
	f := r.Outcome.Failure
	if f == "" {
		f = runevent.FailureInternal
	}
	o := domain.Failed(f)
	o.Reason = r.Outcome.Reason
	p := endWith(o, r.Outcome.Finish)
	p.end.stop = r.Outcome.ChannelStop
	return p, nil
}

func endWith(o execdomain.Outcome, finishReason string) finishPlan {
	return finishPlan{kind: finishEnd, end: ending{outcome: o, finishReason: finishReason}}
}

func callKey(p tool.Pos) ldomain.CallKey {
	return ldomain.CallKey{Node: kernel.NodeID(p.Path), Ordinal: p.Index}
}

// delegationCalls are the delegation calls a parked attempt deferred.
func delegationCalls(o ldomain.AttemptOutcome) []DelegationCall {
	out := make([]DelegationCall, 0, len(o.Delegations))
	for _, d := range o.Delegations {
		out = append(out, DelegationCall{ToolCall: domain.ToolCallID(ldomain.CallID(callKey(d.Pos))), Deferred: d})
	}
	return out
}
