package worker_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/files/worker"
	"github.com/mochyai/mochy/internal/kernel"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// reclaims records the objects it reclaimed and answers with again, err.
type reclaims struct {
	got   []string
	again time.Time
	err   error
}

func (r *reclaims) Do(_ context.Context, o kernel.OwnerID, id domain.ObjectID, st app.Stage) (time.Time, error) {
	r.got = append(r.got, fmt.Sprintf("%s %s %s", o, id, st))
	return r.again, r.err
}

// TestKindsSpec: files.reclaim is the old deadlinePolicy, four at a time.
func TestKindsSpec(t *testing.T) {
	regs := worker.Kinds(&reclaims{})
	if len(regs) != 1 || regs[0].Name != app.KindReclaim || regs[0].MaxConcurrent != 4 {
		t.Fatalf("registrations = %+v", regs)
	}
	want := workdomain.KindSpec{MaxAttempts: 5, Timeout: 30 * time.Second, Retention: time.Hour,
		Backoff: workdomain.BackoffPolicy{Base: time.Second, Cap: 10 * time.Second}}
	if !reflect.DeepEqual(regs[0].Spec, want) {
		t.Errorf("spec = %+v, want %+v", regs[0].Spec, want)
	}
}

// TestKindsHandler: the item reruns at the time the use case names; an
// error retries; a payload that does not decode is final.
func TestKindsHandler(t *testing.T) {
	at := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
	p := []byte(`{"owner":"o1","object_id":"ob1","stage":"pending"}`)
	failed := func(retry bool) workdomain.Outcome {
		return workdomain.Outcome{Kind: workdomain.OutcomeFailed, Retryable: retry, Class: "error"}
	}
	for _, c := range []struct {
		name    string
		payload []byte
		again   time.Time
		err     error
		calls   []string
		want    workdomain.Outcome
	}{
		{"done", p, time.Time{}, nil, []string{"o1 ob1 pending"}, workdomain.Outcome{Kind: workdomain.OutcomeSucceeded}},
		{"reruns", p, at, nil, []string{"o1 ob1 pending"}, workdomain.Outcome{Kind: workdomain.OutcomeSucceeded, Next: &at}},
		{"error retries", p, time.Time{}, errors.New("boom"), []string{"o1 ob1 pending"}, failed(true)},
		{"bad payload is final", []byte(`[`), time.Time{}, nil, nil, failed(false)},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := &reclaims{again: c.again, err: c.err}
			got := worker.Kinds(r)[0].Handler.Handle(t.Context(), workapp.AttemptInput{ItemID: "i", Payload: c.payload})
			if !reflect.DeepEqual(got, c.want) || !reflect.DeepEqual(r.got, c.calls) {
				t.Errorf("outcome = %+v calls %q, want %+v calls %q", got, r.got, c.want, c.calls)
			}
		})
	}
}
