package worker_test

import (
	"context"
	"errors"
	"github.com/mochyai/mochy/internal/run/domain"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/run/worker"
)

var (
	_ worker.Attempts = (*app.Attempts)(nil)
	_ worker.Wakes    = (*app.Wakes)(nil)
)

// calls records what the handlers asked the use cases to do.
type calls struct {
	attempts []app.Attempt
	giveUps  []app.GiveUp
	scopes   []app.EndScope
	facts    []string
	result   app.AttemptResult
	err      error
}

func (c *calls) RunAttempt(_ context.Context, a app.Attempt) (app.AttemptResult, error) {
	c.attempts = append(c.attempts, a)
	return c.result, c.err
}

func (c *calls) FailAbandonedRunIn(_ context.Context, s app.EndScope, g app.GiveUp) error {
	c.giveUps = append(c.giveUps, g)
	c.scopes = append(c.scopes, s)
	return c.err
}

// runsIn are the Tx-bound run reads the handler must pass through
// untouched.
type runsIn struct{ name string }

func (runsIn) Get(context.Context, kernel.RunID) (domain.Record, error) { return domain.Record{}, nil }

func (c *calls) WakeOnFacts(_ context.Context, j app.WakeJob, item string) error {
	c.facts = append(c.facts, item+"@"+string(j.Branch))
	return c.err
}

var lease = kernel.LeaseRef{Key: kernel.WriterKey("b1"), Gen: 7}

func TestGiveUpHandler(t *testing.T) {
	payload, _ := app.EncodeAttempt(app.AttemptPayload{Run: "r1", Exec: "x1", Branch: "b1"})
	scope := app.EndScope{Runs: runsIn{"tx-bound"}}
	for _, c := range []struct {
		name    string
		payload []byte
		err     error
		want    []app.GiveUp
		wantErr error
	}{
		{"gives up through the scope", payload, nil, []app.GiveUp{{Run: "r1", Lease: lease}}, nil},
		{"use-case error passes through", payload, errBoom, []app.GiveUp{{Run: "r1", Lease: lease}}, errBoom},
		{"malformed payload", []byte(`{}`), nil, nil, app.ErrBadPayload},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &calls{err: c.err}
			err := worker.GiveUpHandler(f)(t.Context(), c.payload, lease, scope)
			if !errors.Is(err, c.wantErr) {
				t.Fatalf("err = %v, want %v", err, c.wantErr)
			}
			if !reflect.DeepEqual(f.giveUps, c.want) {
				t.Fatalf("give-ups = %+v, want %+v", f.giveUps, c.want)
			}
			for _, s := range f.scopes {
				if s != scope {
					t.Fatalf("scope = %+v, want %+v", s, scope)
				}
			}
		})
	}
}

var errBoom = errors.New("boom")
