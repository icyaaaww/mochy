package app

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/agui"
	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/domain"
)

// onMachine moves the given channels to send from machine m.
func (e *bindEnv) onMachine(m kernel.MachineID, chans ...domain.ChannelID) {
	for _, id := range chans {
		s := e.routes.chans[id]
		s.Location = domain.Location{Kind: egress.LocationMachine, Machine: m}
		e.routes.chans[id] = s
	}
}

// Old TestChatResolvedProviderFallback_MachineUnavailableFallsToNextCandidate:
// a computer that cannot send is retried, each attempt asking it again and
// sending nothing; then the call moves to the next channel with reason
// machine_unavailable, and the computer's channel is not blamed.
func TestMachineUnavailableFallsToNextCandidate(t *testing.T) {
	e := newBindEnv(t, "a", "b")
	e.onMachine("m1", "a")
	e.sender.notOK = map[egress.Location]bool{egress.LocationMachine: true}
	var log noticeLog
	reply, err := e.run(t, &log, true)
	retries, fallbacks := log.snapshot()
	if err != nil || reply != "ok" || !slices.Equal(e.sender.channels(), []string{"b"}) {
		t.Fatalf("err=%v reply=%q sent=%v", err, reply, e.sender.channels())
	}
	if len(retries) != domain.MaxRetries || len(fallbacks) != 1 || fallbacks[0].From != ref("a") || fallbacks[0].To != ref("b") ||
		fallbacks[0].Reason != domain.ReasonMachineUnavailable {
		t.Fatalf("retries=%d fallbacks=%+v", len(retries), fallbacks)
	}
	// Each attempt asked the computer again: one Ready per attempt, plus
	// the route's one for the server.
	if e.sender.readies != domain.MaxRetries+2 {
		t.Fatalf("readies = %d, want %d", e.sender.readies, domain.MaxRetries+2)
	}
	if !slices.Equal(e.usage.events, []string{"begin:b", "finish:b:ok"}) {
		t.Fatalf("usage = %v: the computer's attempts sent nothing", e.usage.events)
	}
	if marks := e.states.markLog(); len(marks) != 0 {
		t.Fatalf("health marks = %v: a failed path is not the channel's", marks)
	}
}

// Old TestChatResolvedProviderFallback_AllMachineFailureFailsTheRun: with
// only the computer's channels, the server never sends instead and the run
// fails machine_unavailable. Every channel sent from the computer is given
// up together: the second is never tried.
func TestAllMachineChannelsFailTheRun(t *testing.T) {
	e := newBindEnv(t, "a", "b")
	e.onMachine("m1", "a", "b")
	e.sender.notOK = map[egress.Location]bool{egress.LocationMachine: true}
	var log noticeLog
	_, err := e.run(t, &log, false)
	var ce *CallError
	if !errors.As(err, &ce) || ce.FailureKind() != agui.FailureMachineUnavailable || ce.Stop == nil ||
		ce.Stop.Kind != domain.StopAllChannels {
		t.Fatalf("err = %v", err)
	}
	if _, fallbacks := log.snapshot(); len(fallbacks) != 0 || len(e.sender.channels()) != 0 {
		t.Fatalf("fallbacks=%+v sent=%v", fallbacks, e.sender.channels())
	}
}

// A machine channel with no computer chosen (an imported one whose
// pairing was not) is skipped when the route is resolved, as a
// client channel is: the next channel serves at once, nothing is retried,
// asked or blamed, and no fallback is shown.
func TestUnboundMachineChannelIsSkipped(t *testing.T) {
	e := newBindEnv(t, "a", "b")
	e.onMachine("", "a")
	var log noticeLog
	reply, err := e.run(t, &log, true)
	retries, fallbacks := log.snapshot()
	if err != nil || reply != "ok" || !slices.Equal(e.sender.channels(), []string{"b"}) {
		t.Fatalf("err=%v reply=%q sent=%v", err, reply, e.sender.channels())
	}
	if len(retries) != 0 || len(fallbacks) != 0 || e.sender.readies != 1 {
		t.Fatalf("retries=%d fallbacks=%+v readies=%d", len(retries), fallbacks, e.sender.readies)
	}
	if !slices.Equal(e.usage.events, []string{"begin:b", "finish:b:ok"}) || len(e.states.markLog()) != 0 {
		t.Fatalf("usage=%v marks=%v", e.usage.events, e.states.markLog())
	}
}

// With only unbound machine channels nothing can be called: the run fails
// no_model_channel, as with only client channels, and nothing is sent.
func TestOnlyUnboundMachineChannels(t *testing.T) {
	e := newBindEnv(t, "a", "b")
	e.onMachine("", "a", "b")
	_, err := e.run(t, nil, false)
	var ce *CallError
	if !errors.As(err, &ce) || ce.FailureKind() != agui.FailureNoModelChannel || len(e.sender.channels()) != 0 {
		t.Fatalf("err=%v sent=%v", err, e.sender.channels())
	}
}

// A computer that lost the exchange (the path's failure, not the
// upstream's) is retried, then given up with every channel it sends,
// unblamed; the server channel serves.
func TestLostComputerGivesUpItsPath(t *testing.T) {
	e := newBindEnv(t, "a", "b", "c")
	e.onMachine("m1", "a", "b")
	lost := egress.Error{Kind: egress.KindInterrupted, MaybeSent: true, Reason: egress.ReasonExecutorLost}
	for range domain.MaxRetries + 1 {
		e.sender.script["a"] = append(e.sender.script["a"], reply{sendErr: &lost})
	}
	var log noticeLog
	reply, err := e.run(t, &log, true)
	_, fallbacks := log.snapshot()
	if err != nil || reply != "ok" || e.sender.count("a") != domain.MaxRetries+1 || e.sender.count("b") != 0 || e.sender.count("c") != 1 {
		t.Fatalf("err=%v reply=%q sent=%v", err, reply, e.sender.channels())
	}
	if len(fallbacks) != 1 || fallbacks[0].To != ref("c") || fallbacks[0].Reason != domain.ReasonRetriesExhausted {
		t.Fatalf("fallbacks = %+v", fallbacks)
	}
	if marks := e.states.markLog(); len(marks) != 0 {
		t.Fatalf("health marks = %v", marks)
	}
	// The switch records both of the computer's channels as spent.
	if got := e.states.savedLog(); !slices.Equal(got, []string{"c/2", "c/0"}) {
		t.Fatalf("saved %v", got)
	}
}

// An upstream failure sent through the computer is the channel's, as any:
// blamed once its retries are spent.
func TestUpstreamFailureThroughTheComputerIsTheChannels(t *testing.T) {
	e := newBindEnv(t, "a", "b")
	e.onMachine("m1", "a")
	e.sender.script["a"] = failing(domain.MaxRetries+1, 503, overloaded)
	if _, err := e.run(t, nil, true); err != nil {
		t.Fatal(err)
	}
	if marks := e.states.markLog(); !slices.Contains(marks, "failed a|up-a") {
		t.Fatalf("health marks = %v", marks)
	}
}

// A stop while the computer is being asked is the stop, not the computer's
// failure: nothing is retried or given up.
func TestStopDuringTheComputerCheckIsTheStop(t *testing.T) {
	e := newBindEnv(t, "a", "b")
	e.onMachine("m1", "a")
	ctx, cancel := context.WithCancel(context.Background())
	e.sender.onReady = cancel
	e.sender.notOK = map[egress.Location]bool{egress.LocationMachine: true}
	b, err := e.router.Bind(ctx, e.spec)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Release()
	if _, err := b.Model.Generate(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the stop", err)
	}
	if b.Failover.ShouldFailover(ctx, nil, err) {
		t.Fatal("a stop fails over")
	}
}
