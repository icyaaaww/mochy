package worker_test

import (
	"context"
	"errors"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/inbox/worker"
	"github.com/mochyai/mochy/internal/kernel"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// timeOuts records the questions the handler times out and answers err.
type timeOuts struct {
	got []domain.QuestionID
	err error
}

func (q *timeOuts) TimeOut(_ context.Context, id domain.QuestionID) error {
	q.got = append(q.got, id)
	return q.err
}

func timeoutKind(t *testing.T, q worker.TimeOuts) workapp.KindReg {
	t.Helper()
	regs := worker.Kinds(q)
	if len(regs) != 1 || regs[0].Name != app.KindQuestionTimeout {
		t.Fatalf("registrations = %+v", regs)
	}
	return regs[0]
}

// The timeout is the old question settle retry, every 5s without a bound,
// fenced on its own item.
func TestKindsSpec(t *testing.T) {
	r := timeoutKind(t, &timeOuts{})
	s := r.Spec
	if r.MaxConcurrent != 16 || s.MaxAttempts != math.MaxInt32 || s.Backoff.Base != 5*time.Second ||
		s.Backoff.Cap != 5*time.Second || s.Timeout != 30*time.Second || s.Retention != time.Hour {
		t.Fatalf("timeout kind = %d %+v", r.MaxConcurrent, s)
	}
	if got, err := workdomain.FenceKeyFor(s, "item-1", []byte("q_1")); err != nil || got != "work:item-1" {
		t.Fatalf("fence = %q, %v", got, err)
	}
}

// The handler times the payload's question out; an error retries, a
// payload that is not a QuestionID is final.
func TestKindsHandler(t *testing.T) {
	failed := func(retry bool) workdomain.Outcome {
		return workdomain.Outcome{Kind: workdomain.OutcomeFailed, Retryable: retry, Class: "error"}
	}
	for _, c := range []struct {
		name    string
		payload []byte
		err     error
		calls   []domain.QuestionID
		want    workdomain.Outcome
	}{
		{"question timeout", []byte("q_1"), nil, []domain.QuestionID{"q_1"}, workdomain.Outcome{Kind: workdomain.OutcomeSucceeded}},
		{"question timeout error retries", []byte("q_1"), errors.New("boom"), []domain.QuestionID{"q_1"}, failed(true)},
		{"question timeout bad key is final", []byte("a:b"), nil, nil, failed(false)},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := &timeOuts{err: c.err}
			got := timeoutKind(t, q).Handler.Handle(t.Context(), workapp.AttemptInput{ItemID: "item-1",
				Kind: app.KindQuestionTimeout, Payload: c.payload, Lease: kernel.LeaseRef{Key: "k", Gen: 4}})
			if !reflect.DeepEqual(got, c.want) || !slices.Equal(q.got, c.calls) {
				t.Errorf("outcome = %+v after %v, want %+v after %v", got, q.got, c.want, c.calls)
			}
		})
	}
}

// A question's timeout whose outcome cannot be stored tries again 5s
// later, for as long as it fails: the question never stays pending for
// good because the store failed a while (old questionSettleRetry,
// internal/service/ask_user.go:506-512).
func TestQuestionTimeoutRetriesWhileTheStoreFails(t *testing.T) {
	spec := timeoutKind(t, &timeOuts{}).Spec
	now := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	for _, failures := range []int{0, 4, 5, 100, 10000} {
		it, err := workdomain.RestoreItem(workdomain.ItemSnapshot{ID: "i1", Kind: app.KindQuestionTimeout,
			FenceKey: "work:i1", Payload: []byte("q_1"), State: workdomain.Running, Failures: failures, No: 1,
			Attempt: &workdomain.Attempt{No: 1, Lease: kernel.LeaseRef{Key: "work:i1", Gen: 1}}, Spec: spec})
		if err != nil {
			t.Fatal(err)
		}
		out := workdomain.Outcome{Kind: workdomain.OutcomeFailed, Retryable: true, Class: "error"}
		state, due := workdomain.Classify(out, it, now)
		if state != workdomain.Scheduled || due.Sub(now) != 5*time.Second {
			t.Errorf("after %d failures: %v at +%v, want scheduled at +5s", failures, state, due.Sub(now))
		}
	}
}
