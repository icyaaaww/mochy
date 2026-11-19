package loop

import (
	"fmt"

	"github.com/mochyai/mochy/internal/tool"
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
// gen (D-al-6). A settled call writes its settlement. A parking call, or an
// ordinary call whose approval is still asked, is dispatched again by its
// key. An idempotent call runs again; any other is interrupted.
func PlanTakeover(v AttemptView, traits func(name string) ToolTraits, settled map[CallKey]Settlement) []Action {
	out := make([]Action, 0, len(v.Open))
	for _, c := range v.Open {
		t := traits(c.Name)
		s, ok := settled[c.Key]
		switch {
		case ok && s.Kind != "":
			out = append(out, PlanResume(s))
		case t.Parks():
			out = append(out, Action{Key: c.Key, Kind: ActRedispatch})
		case t.Idempotent:
			out = append(out, Action{Key: c.Key, Kind: ActRedispatch})
		default:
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
