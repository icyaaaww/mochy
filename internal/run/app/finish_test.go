package app

import (
	"errors"
	"reflect"
	"testing"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	loop "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/run/domain"
	ldomain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/tool"
)

func ended(k ldomain.OutcomeKind) loop.DriveResult {
	return loop.DriveResult{Kind: loop.Ended, Outcome: ldomain.AttemptOutcome{Kind: k}}
}

func failedWith(f runevent.FailureKind, finish string) loop.DriveResult {
	r := ended(ldomain.OutcomeFailed)
	r.Outcome.Failure, r.Outcome.Finish, r.Outcome.Reason = f, finish, "loop's own cause"
	return r
}

// failure is domain.Failed(f) with the loop's text failedWith gives.
func failure(f runevent.FailureKind) execdomain.Outcome {
	o := domain.Failed(f)
	o.Reason = "loop's own cause"
	return o
}

var channelStop = &wire.RunStop{Kind: "all_channels_failed", Channel: "c", ProviderID: "p", Error: "loop's own cause"}

// stoppedOn is a failure that stopped the run on its channels.
func stoppedOn() loop.DriveResult {
	r := failedWith(runevent.FailureUnavailable, "")
	r.Outcome.ChannelStop = channelStop
	return r
}

func askPark() loop.DriveResult {
	return loop.DriveResult{Kind: loop.Parked, Outcome: ldomain.AttemptOutcome{Waiting: []ldomain.CallKey{{Node: "a1"}}}}
}

// finish keeps what Finish and the host's driveResult ruled together: a
// yield retries even canceled, a committed cancel wins over everything
// else, a failure keeps its kind, finish reason, the loop's text and how
// it stopped on its channels. A park stores no reason: it only hands on
// the delegations to admit.
func TestFinish(t *testing.T) {
	t.Parallel()
	del := loop.DriveResult{Kind: loop.Parked, Outcome: ldomain.AttemptOutcome{
		Delegations: []tool.Deferred{{Pos: tool.Pos{Path: "a1", Index: 1}}}}}
	none := ending{}
	tests := []struct {
		name     string
		r        loop.DriveResult
		canceled bool
		kind     finishKind
		end      ending
		calls    []domain.ToolCallID
		err      error
	}{
		{"yielded retries", loop.DriveResult{Kind: loop.Yielded}, false, finishRetry, none, nil, nil},
		{"yielded retries even canceled", loop.DriveResult{Kind: loop.Yielded}, true, finishRetry, none, nil, nil},
		{"lease lost", loop.DriveResult{Kind: loop.LeaseLost}, false, finishEnd, none, nil, store.ErrLeaseLost},
		{"cancel wins over completed", ended(ldomain.OutcomeDone), true, finishEnd, ending{outcome: domain.Stopped()}, nil, nil},
		{"cancel wins over park", askPark(), true, finishEnd, ending{outcome: domain.Stopped()}, nil, nil},
		{"cancel drops the failure", failedWith(runevent.FailureAuth, ""), true, finishEnd, ending{outcome: domain.Stopped()}, nil, nil},
		{"stopped", loop.DriveResult{Kind: loop.Stopped}, false, finishEnd, ending{outcome: domain.Stopped()}, nil, nil},
		{"deleted branch ends stopped", ended(ldomain.OutcomeCancelled), false, finishEnd, ending{outcome: domain.Stopped()}, nil, nil},
		{"completed", ended(ldomain.OutcomeDone), false, finishEnd, ending{outcome: domain.Completed()}, nil, nil},
		{"budget", ended(ldomain.OutcomeBudgetExhausted), false, finishEnd, ending{outcome: domain.BudgetExhausted()}, nil, nil},
		{"failed", failedWith(runevent.FailureAuth, ""), false, finishEnd, ending{outcome: failure(runevent.FailureAuth)}, nil, nil},
		{"failed without kind", failedWith("", ""), false, finishEnd, ending{outcome: failure(runevent.FailureInternal)}, nil, nil},
		{"failed keeps its finish", failedWith(runevent.FailureOutputTruncated, "length"), false, finishEnd,
			ending{outcome: failure(runevent.FailureOutputTruncated), finishReason: "length"}, nil, nil},
		{"failed keeps its channel stop", stoppedOn(), false, finishEnd,
			ending{outcome: failure(runevent.FailureUnavailable), stop: stoppedOn().Outcome.ChannelStop}, nil, nil},
		{"park on a question admits nothing", askPark(), false, finishPark, none, nil, nil},
		{"park on delegations", del, false, finishPark, none, []domain.ToolCallID{"a1#1"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := finish(tt.r, tt.canceled)
			if !errors.Is(err, tt.err) {
				t.Fatalf("err = %v, want %v", err, tt.err)
			}
			if err != nil {
				return
			}
			if got.kind != tt.kind || got.end != tt.end || len(got.delegations) != len(tt.calls) {
				t.Fatalf("got %+v, want kind %v end %+v calls %v", got, tt.kind, tt.end, tt.calls)
			}
			for i, c := range got.delegations {
				if c.ToolCall != tt.calls[i] {
					t.Fatalf("delegation %d = %s, want %s", i, c.ToolCall, tt.calls[i])
				}
			}
		})
	}
}

// A park without a waiting call still parks: the item sleeps until woken.
func TestParkWithoutCallParks(t *testing.T) {
	t.Parallel()
	got, err := finish(loop.DriveResult{Kind: loop.Parked}, false)
	if err != nil || got.kind != finishPark {
		t.Fatalf("finish = %+v, %v", got, err)
	}
}

func TestDecodeIntent(t *testing.T) {
	t.Parallel()
	for _, b := range [][]byte{nil, []byte(`{}`), []byte(`{"task":`)} {
		if _, err := DecodeIntent(b); !errors.Is(err, ErrBadIntent) {
			t.Errorf("DecodeIntent(%q) err = %v", b, err)
		}
	}
	// Agent, Fork and Session exclude each other, so each carries the fields
	// the others leave.
	for _, in := range []DelegationIntent{
		{Agent: &AgentSelection{PresetID: "p"}, Task: "t", Title: "T", Background: true, Call: "c1"},
		{Task: "t", Title: "T", Fork: true, Background: true, Call: "c2"},
		{Task: "t", Session: "b1", Call: "c3"},
	} {
		b, err := EncodeIntent(in)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeIntent(b)
		if err != nil || !reflect.DeepEqual(got, in) {
			t.Fatalf("round trip of %+v = %+v, %v", in, got, err)
		}
	}
}
