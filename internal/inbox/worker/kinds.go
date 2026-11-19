package worker

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/inbox/domain"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// ErrBadPayload: a timeout item's payload is not a QuestionID; retrying
// cannot fix it.
var ErrBadPayload = errors.New("inbox: bad job payload")

// TimeOuts is what the timeout handler calls; *app.Questions has it.
type TimeOuts interface {
	TimeOut(ctx context.Context, id domain.QuestionID) error
}

// timeoutSpec is the old question timeout's settle retry: an outcome that
// cannot be stored is tried again 5s later, with no bound, so a store that
// fails for a while never leaves the question pending for good
// (internal/service/ask_user.go questionSettleRetry). MaxAttempts only
// keeps the failure count from wrapping.
var timeoutSpec = workdomain.KindSpec{MaxAttempts: math.MaxInt32, Timeout: 30 * time.Second, Retention: time.Hour,
	Backoff: workdomain.BackoffPolicy{Base: 5 * time.Second, Cap: 5 * time.Second}}

// Kinds is inbox's work registration: app.KindQuestionTimeout on q, whose
// payload is the QuestionID. One not yet due reschedules the running item
// in the same Tx; work runs it again then.
func Kinds(q TimeOuts) []workapp.KindReg {
	return []workapp.KindReg{{Name: app.KindQuestionTimeout, Spec: timeoutSpec, MaxConcurrent: 16,
		Handler: workapp.HandlerFunc(func(ctx context.Context, in workapp.AttemptInput) workdomain.Outcome {
			if err := timeOut(ctx, q, in.Payload); err != nil {
				return workapp.Fail(err, func(err error) bool { return errors.Is(err, ErrBadPayload) })
			}
			return workdomain.Outcome{Kind: workdomain.OutcomeSucceeded}
		})}}
}

func timeOut(ctx context.Context, q TimeOuts, payload []byte) error {
	id, err := domain.ParseQuestionID(string(payload))
	if err != nil {
		return fmt.Errorf("%w: question timeout %q: %w", ErrBadPayload, payload, err)
	}
	return q.TimeOut(ctx, id)
}
