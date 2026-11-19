package app

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/work/domain"
)

// HandlerFunc is a function as a Handler; a kind's owner registers its
// handler as one.
type HandlerFunc func(ctx context.Context, in AttemptInput) domain.Outcome

func (f HandlerFunc) Handle(ctx context.Context, in AttemptInput) domain.Outcome { return f(ctx, in) }

// Fail is the outcome of a handler that returned err. A lost lease
// yields: another holder took the item over and its attempt stands, and
// work's End then fails on the fence. Any other error is a failure,
// retryable unless final reports that retrying cannot fix it, or the
// database refused the data (store.ErrRejected): the same input is refused
// every time, so the item goes Dead instead of retrying until its budget
// runs out.
func Fail(err error, final func(error) bool) domain.Outcome {
	if errors.Is(err, store.ErrLeaseLost) {
		return domain.Outcome{Kind: domain.OutcomeYielded}
	}
	retry := !errors.Is(err, store.ErrRejected) && (final == nil || !final(err))
	return domain.Outcome{Kind: domain.OutcomeFailed, Retryable: retry, Class: "error"}
}
