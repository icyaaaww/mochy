package app

import (
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/agui"
	"github.com/mochyai/mochy/internal/model/domain"
)

// CallError is a model call failure the model context gave up on: failover
// already ran, so the caller ends the turn with its FailureKind. Kind, when
// set, is a failure no call attempt classified: the route had nothing to
// call.
// Stop, when set, is how the run stopped on its channels.
type CallError struct {
	Class     domain.FailureClass
	Kind      agui.FailureKind
	Status    int
	MidStream bool
	Stop      *CallStop
	Err       error
}

// noChannel is a route with no channel to call, bound or ready.
func noChannel(err error) *CallError {
	return &CallError{Kind: agui.FailureNoModelChannel, Err: err}
}

// startError is a chain that cannot start: a switch to a provider with no
// channel for the model, a switch with no channel left, or the branch's
// channel gone with nothing else to call.
func startError(err error) *CallError {
	switch {
	case errors.Is(err, domain.ErrUnknownChannel):
		return &CallError{Kind: agui.FailureUnknownChannel, Err: err}
	case errors.Is(err, domain.ErrNoOtherChannel):
		return &CallError{Kind: agui.FailureNoOtherChannel, Err: err}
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

func (e *CallError) FailureKind() agui.FailureKind {
	if e.Kind != "" {
		return e.Kind
	}
	switch e.Class {
	case domain.FailAuth:
		return agui.FailureAuth
	case domain.FailRateLimited:
		return agui.FailureRateLimited
	case domain.FailQuota:
		return agui.FailureQuota
	case domain.FailUnavailable:
		return agui.FailureUnavailable
	case domain.FailBadRequest:
		return agui.FailureBadRequest
	case domain.FailContextOverflow:
		return agui.FailureContextOverflow
	case domain.FailContentFiltered:
		return agui.FailureContentFiltered
	case domain.FailInterrupted:
		return agui.FailureInterrupted
	default:
		return agui.FailureInternal
	}
}
