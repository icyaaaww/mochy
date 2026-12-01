package loop

import (
	"fmt"

	"github.com/mochyai/mochy/internal/tool"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// ActionKind is what to do with one call after it ran or was resumed.
type ActionKind int

const (
	// ActResult writes the call's terminal result.
	ActResult ActionKind = iota
	// ActBackground writes a yielded receipt; the call goes on in the
	// background.
	ActBackground
	// ActAsk records the question; the call parks.
	ActAsk
	// ActDelegate hands the Deferred to run; the call parks.
	ActDelegate
	// ActRedispatch runs the call again.
	ActRedispatch
	// ActInterrupted, ActCancelled and ActDenied write a result saying the
	// call did not run to its end.
	ActInterrupted
	ActCancelled
	ActDenied
	// ActSettled writes the result a settlement carries.
	ActSettled
)

// Action is the decision for call Key.
type Action struct {
	Key      CallKey
	Kind     ActionKind
	Outcome  DispatchOutcome
	Settle   Settlement
	Deferred *tool.Deferred
}

// Parks reports whether the call stays open after the action.
func (a Action) Parks() bool { return a.Kind == ActAsk || a.Kind == ActDelegate }

// ClassifyDispatch maps what a dispatched call returned to its action. A
// background Deferred may come from any yieldable tool; a question or a
// delegation only from a tool that declares it (D-al-21).
func ClassifyDispatch(k CallKey, t ToolTraits, o DispatchOutcome) (Action, error) {
	a := Action{Key: k, Outcome: o, Deferred: o.Deferred}
	if o.Deferred == nil {
		a.Kind = ActResult
		return a, nil
	}
	switch kind := o.Deferred.Kind; {
	case kind == tool.DeferBackground:
		a.Kind = ActBackground
	case kind != t.Defers:
		return Action{}, fmt.Errorf("%w: %s from a tool declaring %q", ErrDeferredMismatch, kind, t.Defers)
	case kind == tool.DeferQuestion:
		a.Kind = ActAsk
	case kind == tool.DeferDelegation || kind == tool.DeferSessionMessage:
		a.Kind = ActDelegate
	default:
		return Action{}, fmt.Errorf("%w: %q", ErrDeferredMismatch, kind)
	}
	return a, nil
}

// PlanTakeover decides each open call of a view taken over from an earlier
// gen. Open calls are walked in call order while tracking two barriers:
//   - interruptedBarrier: an already-adopted non-idempotent barrier call was
//     interrupted, so subsequent ordinary calls and unadmitted parking calls
//     must not run on an unknown state;
//   - envDenied (or priorEnvDenied[c.Key] for an approval denial already
//     committed earlier in the same assistant turn): an earlier use_environment
//     call was denied, so subsequent non-parking calls that need the
//     environment World are interrupted rather than running on the old focus.
func PlanTakeover(v AttemptView, traits func(name string) ToolTraits, needsWorld func(OpenCall) bool, settled map[CallKey]Settlement, adopted map[CallKey]bool, priorEnvDenied map[CallKey]bool) []Action {
	out := make([]Action, 0, len(v.Open))
	interruptedBarrier := false
	envDenied := false
	for _, c := range v.Open {
		t := traits(c.Name)
		s, ok := settled[c.Key]
		switch {
		case ok && s.Kind != "":
			act := PlanResume(s)
			if c.Name == toolsdomain.ToolUseEnvironment && act.Kind == ActDenied {
				envDenied = true
			}
			out = append(out, act)
		case t.Parks():
			if !interruptedBarrier || adopted[c.Key] {
				out = append(out, Action{Key: c.Key, Kind: ActRedispatch})
			} else {
				out = append(out, Action{Key: c.Key, Kind: ActInterrupted})
			}
		case interruptedBarrier:
			out = append(out, Action{Key: c.Key, Kind: ActInterrupted})
		case (envDenied || priorEnvDenied[c.Key]) && needsWorld != nil && needsWorld(c):
			out = append(out, Action{Key: c.Key, Kind: ActInterrupted})
		case t.Idempotent || !adopted[c.Key]:
			out = append(out, Action{Key: c.Key, Kind: ActRedispatch})
		default:
			if !t.ConcurrentSafe {
				interruptedBarrier = true
			}
			out = append(out, Action{Key: c.Key, Kind: ActInterrupted})
		}
	}
	return out
}

// PlanResume maps a settlement to an action. An approval that is still
// asked, or was granted, dispatches the call again: the tool had not run.
// A refused or unanswered approval is denied.
func PlanResume(s Settlement) Action {
	a := Action{Key: s.Key, Settle: s}
	switch {
	case s.Intent == IntentApproval && (s.Kind == SettleAsked || s.Kind == SettleAnswer && s.Approved):
		a.Kind = ActRedispatch
	case s.Intent == IntentApproval:
		a.Kind = ActDenied
	case s.Kind == SettleAsked:
		a.Kind = ActRedispatch
	default:
		a.Kind = ActSettled
	}
	return a
}

// CloseOnCancel closes every open call of v as cancelled (D-al-5).
func CloseOnCancel(v AttemptView) []Action {
	out := make([]Action, len(v.Open))
	for i, c := range v.Open {
		out[i] = Action{Key: c.Key, Kind: ActCancelled}
	}
	return out
}
