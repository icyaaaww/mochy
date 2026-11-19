// Package worker is the files work entry: Kinds, the full registration of
// files.reclaim, which host only collects.
package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// Reclaims is what files.reclaim runs; *app.ReclaimObject has it. A
// non-zero time reruns the item then.
type Reclaims interface {
	Do(ctx context.Context, owner kernel.OwnerID, id domain.ObjectID, stage app.Stage) (time.Time, error)
}

// ErrBadPayload is a files.reclaim payload that does not decode; retrying
// cannot fix it.
var ErrBadPayload = errors.New("files: bad reclaim payload")

// reclaimSpec is the old deadlinePolicy.
var reclaimSpec = workdomain.KindSpec{MaxAttempts: 5, Timeout: 30 * time.Second, Retention: time.Hour,
	Backoff: workdomain.BackoffPolicy{Base: time.Second, Cap: 10 * time.Second}}

// Kinds is files' work registration: files.reclaim on r.
func Kinds(r Reclaims) []workapp.KindReg {
	return []workapp.KindReg{{Name: app.KindReclaim, Spec: reclaimSpec, MaxConcurrent: 4,
		Handler: workapp.HandlerFunc(func(ctx context.Context, in workapp.AttemptInput) workdomain.Outcome {
			next, err := reclaim(ctx, r, in.Payload)
			switch {
			case err != nil:
				return workapp.Fail(err, func(err error) bool { return errors.Is(err, ErrBadPayload) })
			case next.IsZero():
				return workdomain.Outcome{Kind: workdomain.OutcomeSucceeded}
			}
			return workdomain.Outcome{Kind: workdomain.OutcomeSucceeded, Next: &next}
		})}}
}

func reclaim(ctx context.Context, r Reclaims, payload []byte) (time.Time, error) {
	var p app.ReclaimPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return time.Time{}, fmt.Errorf("%w: %w", ErrBadPayload, err)
	}
	return r.Do(ctx, p.Owner, p.ObjectID, p.Stage)
}
