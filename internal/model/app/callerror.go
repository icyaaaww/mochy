package app

import (
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

// CallError is a model call failure the model context gave up on: failover
// already ran, so the caller ends the turn with its FailureKind. Kind, when
// set, is a failure no call attempt classified: the route had nothing to
// call.
// Stop, when set, is how the run stopped on its channels.
type CallError struct {
	Class     domain.FailureClass
	Kind      runevent.FailureKind
	Status    int
	MidStream bool
	Stop      *CallStop
	Err       error
}

// noChannel is a route with no channel to call, bound or ready. When at least
// one bound computer channel was skipped as unavailable (and nothing else is
// ready), it reports machine_unavailable; only unbound machine channels or
// other skip reasons stay no_model_channel.
func noChannel(err error) *CallError {
	var nr *domain.NoReadyError
	if errors.As(err, &nr) && hasBoundMachineUnavailable(nr.Hops) {
		return &CallError{Kind: runevent.FailureMachineUnavailable, Err: err}
	}
	return &CallError{Kind: runevent.FailureNoModelChannel, Err: err}
}

func hasBoundMachineUnavailable(hops []domain.Hop) bool {
	for _, h := range hops {
		if !h.Location.Unbound() && h.Reason == domain.SkipMachineUnavailable {
			return true
		}
	}
	return false
}

// startError is a chain that cannot start: a switch to a provider with no
// channel for the model, a switch with no channel left, or the branch's
// channel gone with nothing else to call.
func startError(err error) *CallError {
	switch {
	case errors.Is(err, domain.ErrUnknownChannel):
		return &CallError{Kind: runevent.FailureUnknownChannel, Err: err}
	case errors.Is(err, domain.ErrNoOtherChannel):
		return &CallError{Kind: runevent.FailureNoOtherChannel, Err: err}
	}
	return &CallError{Class: domain.FailUnavailable, Err: err}
}

func (e *CallError) Error() string {
	if e.Kind != "" {
		return fmt.Sprintf("model call failed (%s): %v", e.Kind, e.Err)
	}
	if e.Status != 0 {
		return fmt.Sprintf("model call failed (%s, status %d): %v", e.Class, e.Status, e.Err)
	}
	return fmt.Sprintf("model call failed (%s): %v", e.Class, e.Err)
}

func (e *CallError) Unwrap() error { return e.Err }

// Retryable is false: the call already retried and switched channels.
func (e *CallError) Retryable() bool { return false }

func (e *CallError) FailureKind() runevent.FailureKind {
	if e.Kind != "" {
		return e.Kind
	}
	switch e.Class {
	case domain.FailAuth:
		return runevent.FailureAuth
	case domain.FailRateLimited:
		return runevent.FailureRateLimited
	case domain.FailQuota:
		return runevent.FailureQuota
	case domain.FailUnavailable:
		return runevent.FailureUnavailable
	case domain.FailBadRequest:
		return runevent.FailureBadRequest
	case domain.FailContextOverflow:
		return runevent.FailureContextOverflow
	case domain.FailContentFiltered:
		return runevent.FailureContentFiltered
	case domain.FailInterrupted:
		return runevent.FailureInterrupted
	default:
		return runevent.FailureInternal
	}
}

func callErrorToRouteStop(ce *CallError) *domain.RouteStop {
	if ce == nil || ce.Stop == nil {
		return nil
	}
	msg := ""
	if ce.Err != nil {
		msg = ce.Err.Error()
	}
	return &domain.RouteStop{
		Kind:        ce.Stop.Kind,
		Channel:     ce.Stop.Channel,
		At:          ce.Stop.At,
		Class:       ce.Class,
		FailureKind: string(ce.Kind),
		Status:      ce.Status,
		MidStream:   ce.MidStream,
		Message:     msg,
	}
}

func routeStopToCallError(s *domain.RouteStop) *CallError {
	if s == nil {
		return nil
	}
	var inner error
	if s.Message != "" {
		inner = errors.New(s.Message)
	} else {
		inner = errors.New(string(s.Kind))
	}
	return &CallError{
		Class:     s.Class,
		Kind:      runevent.FailureKind(s.FailureKind),
		Status:    s.Status,
		MidStream: s.MidStream,
		Stop:      &CallStop{Kind: s.Kind, Channel: s.Channel, At: s.At},
		Err:       inner,
	}
}
