package loop

import (
	"cmp"
	"slices"

	"github.com/mochyai/mochy/internal/agui"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/tool"
)

// InputItem is one inbox item waiting to be claimed.
type InputItem struct {
	ID  string
	Seq kernel.Seq
}

// ClaimPlan is the items one round boundary claims, in Seq order. First
// marks a claim at the run's first boundary, where the injectors
// contribute; it may claim no item. What waited for a new run was moved
// into history by the run's admission.
type ClaimPlan struct {
	Items []InputItem
	First bool
}

// StepInput is what an attempt knows that is not a fact of the branch.
// Dispatched holds the parked calls this attempt has dispatched; a new
// attempt starts with none. LastStop and LastFinish are the stop and the
// provider's finish reason of this attempt's last round. EmptyTurn: the
// model's last response held nothing and was not committed; LastStop is
// then that response's stop. Injected: this attempt has consulted the
// injectors for the run's first boundary. Overflow: the attempt's last
// request was refused as too long, nothing of it shown or committed.
type StepInput struct {
	Pending       []InputItem
	Dispatched    map[CallKey]bool
	StopRequested bool
	LastStop      StopReason
	LastFinish    string
	EmptyTurn     bool
	Injected      bool
	Overflow      *Overflow
}

// StepKind is what an attempt does at a boundary.
type StepKind int

const (
	StepCall StepKind = iota
	StepCancel
	StepDispatch
	StepPark
	StepClaim
	StepCompact
	StepFinish
)

// Step is the decision at one boundary. Keep is the node a compaction
// keeps the path raw from.
type Step struct {
	Kind    StepKind
	Claim   ClaimPlan
	Calls   []CallKey
	Keep    int
	Outcome AttemptOutcome
}

// NextStep decides the boundary. A round of this run cut short by its
// finish reason ends the attempt as failed before anything else, its calls
// undispatched (docs-3#8). Open calls park the attempt only once
// every one of them has been dispatched by it (D-al-15); otherwise the
// undispatched ones are dispatched first. Inputs are claimed only with no
// open call (D-al-3); the run's first boundary claims, with no item, so
// that the injectors contribute once per run. An empty response cut short
// by its finish reason fails like a cut round, anchored on the last node
// (code:chat persistRound). A request refused as too long compacts the
// path and calls again, or, with nothing to compact, fails the run as a
// context overflow (PlanOverflow); a refusal is no round and takes none of
// the budget. The turn is finished when this run's own assistant node ends
// the path or its last response was empty: no model call of the run is
// left, so what is pending then waits for the wake run the end opens
// (code:inbox#72).
func NextStep(v AttemptView, in StepInput) Step {
	if in.StopRequested {
		return Step{Kind: StepCancel}
	}
	if v.CutShort() || in.EmptyTurn && isCut(in.LastStop) {
		return Step{Kind: StepFinish, Outcome: cutShort(v, in)}
	}
	if o := in.Overflow; o != nil {
		if o.Keep < 0 {
			return Step{Kind: StepFinish, Outcome: Failed(v, agui.FailureContextOverflow, o.Failure())}
		}
		return Step{Kind: StepCompact, Keep: o.Keep}
	}
	if len(v.Open) > 0 {
		var undispatched, waiting []CallKey
		for _, c := range v.Open {
			if in.Dispatched[c.Key] {
				waiting = append(waiting, c.Key)
			} else {
				undispatched = append(undispatched, c.Key)
			}
		}
		if len(undispatched) > 0 {
			return Step{Kind: StepDispatch, Calls: undispatched}
		}
		return Step{Kind: StepPark, Outcome: AttemptOutcome{Kind: OutcomeParked, Waiting: waiting}}
	}
	if in.EmptyTurn || v.LastRole == wire.RoleAssistant && v.LastRun == v.Run {
		return Step{Kind: StepFinish, Outcome: AttemptOutcome{Kind: OutcomeDone, Stop: in.LastStop}}
	}
	first := v.First()
	if (len(in.Pending) > 0 || first && !in.Injected) && v.Budget() > 0 {
		p := PlanClaim(in.Pending)
		p.First = first
		return Step{Kind: StepClaim, Claim: p}
	}
	if v.Budget() == 0 {
		return Step{Kind: StepFinish, Outcome: BudgetExhausted(v)}
	}
	return Step{Kind: StepCall}
}

// PlanClaim claims every pending item at once, in Seq order.
func PlanClaim(pending []InputItem) ClaimPlan {
	items := slices.Clone(pending)
	slices.SortStableFunc(items, func(a, b InputItem) int { return cmp.Compare(a.Seq, b.Seq) })
	return ClaimPlan{Items: items}
}

// OutcomeKind is how an attempt ended, for run to record.
type OutcomeKind string

const (
	OutcomeDone            OutcomeKind = "done"
	OutcomeParked          OutcomeKind = "parked"
	OutcomeCancelled       OutcomeKind = "cancelled"
	OutcomeFailed          OutcomeKind = "failed"
	OutcomeBudgetExhausted OutcomeKind = "budget_exhausted"
)

// AttemptOutcome is the conclusion handed to run; the loop writes no run
// state (D-al-20). Anchor is the node a failure attaches to; Finish is the
// provider's finish reason of a round that ended the run; Reason is the
// FailureText of a failure; ChannelStop how a failure stopped the run on
// its channels, as run_stopped said it.
type AttemptOutcome struct {
	Kind        OutcomeKind
	Stop        StopReason
	Failure     FailureKind
	Finish      string
	Reason      string
	ChannelStop *wire.RunStop
	Anchor      kernel.NodeID
	Waiting     []CallKey
	Delegations []tool.Deferred
	HeadSeq     kernel.Seq
}

// Failed is the outcome of an attempt that ended with failure kind f after
// the last node of v; cause is the failure's text, without its layers.
func Failed(v AttemptView, f FailureKind, cause string) AttemptOutcome {
	return AttemptOutcome{Kind: OutcomeFailed, Stop: StopFailed, Failure: f, Anchor: v.LastNode,
		Reason: FailureText(f, "", cause)}
}

// BudgetExhausted is the outcome of an attempt out of rounds after the
// last node of v.
func BudgetExhausted(v AttemptView) AttemptOutcome {
	return AttemptOutcome{Kind: OutcomeBudgetExhausted, Stop: StopBudgetExhausted, Failure: agui.FailureBudgetExhausted,
		Anchor: v.LastNode, Reason: FailureText(agui.FailureBudgetExhausted, "", "")}
}

func isCut(s StopReason) bool {
	_, ok := cutFailure(s)
	return ok
}

// cutShort is the outcome of a run whose last round was cut short. A view
// rebuilt after a crash has no finish reason: the round fails interrupted.
func cutShort(v AttemptView, in StepInput) AttemptOutcome {
	o := Failed(v, agui.FailureInterrupted, "")
	if f, ok := cutFailure(in.LastStop); ok {
		o.Failure, o.Finish, o.Reason = f, in.LastFinish, FailureText(f, in.LastFinish, "")
	}
	return o
}
