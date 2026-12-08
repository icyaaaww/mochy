package app

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/work/domain"
)

// A handler that ignores cancellation is ended as TimedOut once the grace
// after its Deadline ran out, but keeps its slot until it returns.
func TestTimeoutGraceEndsStuckHandler(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		started := make(chan struct{})
		e := newEnv(t, handlerFunc(func(context.Context, AttemptInput) domain.Outcome {
			close(started)
			<-release
			return domain.Outcome{Kind: domain.OutcomeSucceeded}
		}), 1)
		p := e.process("h1")
		id := e.enqueue(t, "")
		_, done := e.start(t, p, id)
		<-started
		deadline := testStart.Add(testKindSpec().Timeout)
		e.clock.AdvanceTo(deadline)
		<-time.After(p.opts.TimeoutGrace - time.Nanosecond)
		synctest.Wait()
		if n := len(e.items.endCalls()); n != 0 {
			t.Fatalf("%d End calls before the grace ran out, want none", n)
		}
		<-time.After(time.Nanosecond)
		synctest.Wait()
		ends := e.items.endCalls()
		if len(ends) != 1 || ends[0].out.Kind != domain.OutcomeTimedOut || ends[0].err != nil {
			t.Fatalf("ends %+v, want one End(TimedOut)", ends)
		}
		select {
		case <-done:
			t.Fatal("slot returned before the handler")
		default:
		}
		close(release)
		<-done
		if n := len(e.items.endCalls()); n != 1 {
			t.Fatalf("End calls %d after the late return", n)
		}
	})
}

func TestHandlerFailures(t *testing.T) {
	later := testStart.Add(time.Hour)
	cases := []struct {
		name    string
		handler handlerFunc
		want    domain.Outcome
		state   domain.ItemState
	}{
		{"panic", func(context.Context, AttemptInput) domain.Outcome { panic("boom") },
			domain.Outcome{Kind: domain.OutcomeFailed, Class: "panic"}, domain.Dead},
		{"invalid outcome", func(context.Context, AttemptInput) domain.Outcome {
			return domain.Outcome{Kind: domain.OutcomeYielded, Next: &later}
		}, domain.Outcome{Kind: domain.OutcomeFailed, Class: "invalid_outcome"}, domain.Dead},
		{"success", func(context.Context, AttemptInput) domain.Outcome {
			return domain.Outcome{Kind: domain.OutcomeSucceeded}
		}, domain.Outcome{Kind: domain.OutcomeSucceeded}, domain.Succeeded},
		// memory-2#20: a row the database refuses is refused again; the item
		// is Dead after one attempt, not retried every backoff until the
		// kind's attempts run out.
		{"database refused the row", func(context.Context, AttemptInput) domain.Outcome {
			return Fail(fmt.Errorf("save: %w", store.ErrRejected), nil)
		}, domain.Outcome{Kind: domain.OutcomeFailed, Class: "error"}, domain.Dead},
		{"failure that can pass", func(context.Context, AttemptInput) domain.Outcome {
			return Fail(errors.New("connection reset"), nil)
		}, domain.Outcome{Kind: domain.OutcomeFailed, Retryable: true, Class: "error"}, domain.Scheduled},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, c.handler, 1)
			id := e.enqueue(t, "")
			_, done := e.start(t, e.process("h1"), id)
			<-done
			ends := e.items.endCalls()
			if len(ends) != 1 || ends[0].out != c.want {
				t.Fatalf("ends %+v, want %+v", ends, c.want)
			}
			if s := e.items.item(id); s.State != c.state {
				t.Fatalf("state %v, want %v", s.State, c.state)
			}
		})
	}
}

// A handler that already ended its attempt in its own committed Tx sets
// Recorded, so RunAttempt skips Items.End; without Recorded, RunAttempt calls
// Items.End once.
func TestRecordedOutcomeSkipsEnd(t *testing.T) {
	for _, tc := range []struct {
		name     string
		recorded bool
		wantEnds int
	}{
		{"recorded skips End", true, 0},
		{"unrecorded calls End once", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, handlerFunc(func(context.Context, AttemptInput) domain.Outcome {
				return domain.Outcome{Kind: domain.OutcomeSucceeded, Recorded: tc.recorded}
			}), 1)
			id := e.enqueue(t, "")
			_, done := e.start(t, e.process("h1"), id)
			<-done
			if ends := e.items.endCalls(); len(ends) != tc.wantEnds {
				t.Fatalf("End calls = %d (%+v), want %d", len(ends), ends, tc.wantEnds)
			}
		})
	}
}
