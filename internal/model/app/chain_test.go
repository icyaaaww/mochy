package app

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/agui"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/domain"
)

// The channel chain across calls and runs: always from the top, no going
// back within a failure chain, the suspect window, the user's choice and
// continuing, ported from the old internal/biz/model_retry_internal_test.go,
// chat_provider_fallback_test.go and internal/service/start_run_test.go.

func hk(id string) string { return id + "|up-" + id }

// turn runs one more turn on b.
func turn(t *testing.T, b Bound) (string, error) {
	t.Helper()
	n := 0
	return agentRun(t, b, true, &n)
}

// Old TestSeriesRetriesTheTopAfterAServedCall: after a served call the chain
// looks for a channel from the top again, and a channel spent within the
// window gets one retry, not ten.
func TestChainRetriesTheTopAfterAServedCall(t *testing.T) {
	e := newBindEnv(t, "a", "b", "c")
	e.sender.script["a"] = failing(13, 503, overloaded)
	e.sender.script["b"] = append([]reply{{status: 200, body: []string{"ok"}}}, failing(11, 503, overloaded)...)
	b, err := e.router.Bind(context.Background(), e.spec)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Release()
	if reply, err := turn(t, b); err != nil || reply != "ok" || e.sender.count("a") != 11 || e.sender.count("b") != 1 {
		t.Fatalf("first turn: %q %v, calls %d/%d", reply, err, e.sender.count("a"), e.sender.count("b"))
	}
	// B serves a while, then fails: A, suspect, is tried first, briefly,
	// then C, which A's chain never reached.
	if reply, err := turn(t, b); err != nil || reply != "ok" {
		t.Fatalf("second turn: %q %v", reply, err)
	}
	if a, bb, c := e.sender.count("a"), e.sender.count("b"), e.sender.count("c"); a != 13 || bb != 12 || c != 1 {
		t.Fatalf("calls %d/%d/%d", a, bb, c)
	}
	if got := e.states.markLog(); !slices.Equal(got, []string{"failed " + hk("a"), "failed " + hk("b"), "failed " + hk("a")}) {
		t.Fatalf("health %v", got)
	}
	if s := e.states.route("b1"); s.Channel.ID != "c" || len(s.Failed) != 0 {
		t.Fatalf("a served call keeps %+v", s)
	}
}

// Old TestSeriesDoesNotGoBackWithinAFailureChain and
// TestAllSuspectChainGetsFullRetries: channels spent one after another,
// with no call served between, are not tried again: A, then B, then C,
// each in full even when every one is suspect.
func TestChainDoesNotGoBack(t *testing.T) {
	for _, suspect := range []bool{false, true} {
		e := newBindEnv(t, "a", "b", "c")
		if suspect {
			for _, id := range []string{"a", "b", "c"} {
				e.states.failures[hk(id)] = time.Now()
			}
		}
		for _, id := range []string{"a", "b", "c"} {
			e.sender.script[id] = failing(11, 503, overloaded)
		}
		_, err := e.run(t, nil, true)
		var ce *CallError
		if !errors.As(err, &ce) || ce.Stop == nil || ce.Stop.Kind != domain.StopAllChannels {
			t.Fatalf("suspect=%v: %v", suspect, err)
		}
		for _, id := range []string{"a", "b", "c"} {
			if n := e.sender.count(id); n != 11 {
				t.Fatalf("suspect=%v: %s called %d times", suspect, id, n)
			}
		}
	}
}

// Old TestSuspectShortenedOnlyWithSomewhereBetter: a suspect channel is
// tried briefly only while a channel neither spent nor suspect is left to
// go to; otherwise it gets its full retries.
func TestSuspectShortenedOnlyWithSomewhereBetter(t *testing.T) {
	recent := time.Now().Add(-time.Minute)
	for _, c := range []struct {
		name    string
		chans   []domain.ChannelID
		suspect []string
		spent   []string
		window  time.Duration
		want    int
	}{
		{"healthy channel left", []domain.ChannelID{"a", "b", "c"}, []string{"a"}, nil, 0, 2},
		{"only channel", []domain.ChannelID{"a"}, []string{"a"}, nil, 0, 11},
		{"every other channel suspect", []domain.ChannelID{"a", "b", "c"}, []string{"a", "b", "c"}, nil, 0, 11},
		{"every other channel spent", []domain.ChannelID{"a", "b", "c"}, []string{"a"}, []string{"b", "c"}, 0, 11},
		{"the healthy one spent", []domain.ChannelID{"a", "b", "c"}, []string{"a", "b"}, []string{"c"}, 0, 11},
		{"marked past the window", []domain.ChannelID{"a", "b"}, []string{"a"}, nil, domain.SuspectWindow, 11},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newBindEnv(t, c.chans...)
			for _, id := range c.suspect {
				e.states.failures[hk(id)] = recent.Add(-c.window)
			}
			if c.spent != nil {
				var keys []string
				for _, id := range c.spent {
					keys = append(keys, hk(id))
				}
				e.states.routes["b1"] = domain.RouteState{Model: "m1", Run: "run-1", Channel: ref("a"), Failed: keys}
			}
			for _, id := range c.chans {
				e.sender.script[string(id)] = failing(11, 503, overloaded)
			}
			_, _ = e.run(t, nil, true)
			if n := e.sender.count("a"); n != c.want {
				t.Fatalf("a called %d times, want %d", n, c.want)
			}
		})
	}
}

// Old TestChosenChannelGetsFullRetries: the channel a user chose gets its
// full retries whatever its mark says, and the mark stays until an outcome
// changes it; starting on it unchosen, it is suspect again.
func TestChosenChannelGetsFullRetries(t *testing.T) {
	for _, c := range []struct {
		name   string
		state  domain.RouteState
		manual bool
		want   int
	}{
		{"continue by hand on the run's channel", domain.RouteState{Model: "m1", Run: "run-0", Admit: "k1", Channel: ref("a"),
			Chosen: true}, true, 11},
		{"continue on a channel", *(&domain.RouteState{Model: "m1", Run: "run-0", Channel: ref("b")}).Switched("k1", "a"), false, 11},
		{"a new message on it", domain.RouteState{Model: "m1", Run: "run-0", Channel: ref("a")}, true, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newBindEnv(t, "a", "b", "c")
			if c.manual {
				e.manual()
			}
			e.spec.Admit = "k1"
			e.states.failures[hk("a")] = time.Now()
			e.states.routes["b1"] = c.state
			e.sender.script["a"] = failing(11, 503, overloaded)
			_, _ = e.run(t, nil, true)
			if n := e.sender.count("a"); n != c.want {
				t.Fatalf("a called %d times, want %d", n, c.want)
			}
		})
	}
}

// Old TestManualSwitchContinuesOnAnotherChannel: with switching by hand a
// run ends on its channel; continuing with a switch runs on another
// channel and never calls the one it left; a new message stays on the
// channel the conversation last used.
func TestManualSwitchContinuesOnAnotherChannel(t *testing.T) {
	e := newBindEnv(t, "a", "b")
	e.manual()
	e.sender.script["a"] = failing(30, 503, overloaded)
	if _, err := e.run(t, nil, true); err == nil || e.sender.count("a") != 11 || e.sender.count("b") != 0 {
		t.Fatalf("run on the failing channel: %v, calls %d/%d", err, e.sender.count("a"), e.sender.count("b"))
	}
	if err := e.router.Continue(context.Background(), owner, "b1", "k2", true, ""); err != nil {
		t.Fatal(err)
	}
	e.spec.Run, e.spec.Admit = "run-2", "k2"
	if reply, err := e.run(t, nil, true); err != nil || reply != "ok" || e.sender.count("a") != 11 || e.sender.count("b") != 1 {
		t.Fatalf("continue with a switch: %q %v, calls %d/%d", reply, err, e.sender.count("a"), e.sender.count("b"))
	}
	e.spec.Run, e.spec.Admit = "run-3", "k3"
	if reply, err := e.run(t, nil, true); err != nil || reply != "ok" || e.sender.count("a") != 11 || e.sender.count("b") != 2 {
		t.Fatalf("next message: %q %v, calls %d/%d", reply, err, e.sender.count("a"), e.sender.count("b"))
	}
}

// Old TestManualContinueStaysOrGoesWhereAsked and
// TestManualStopWithChannelsLeftResumesTheChannel: by hand, a plain
// continue after the run stopped with channels left retries the same
// channel in full and does not switch; continuing on a named channel runs
// there.
func TestManualContinueStaysOrGoesWhereAsked(t *testing.T) {
	e := newBindEnv(t, "a", "b", "c")
	e.manual()
	e.sender.script["a"] = failing(30, 503, overloaded)
	e.sender.script["b"] = failing(30, 503, overloaded)
	_, _ = e.run(t, nil, true)
	if err := e.router.Continue(context.Background(), owner, "b1", "k2", false, ""); err != nil {
		t.Fatal(err)
	}
	e.spec.Run, e.spec.Admit = "run-2", "k2"
	if _, err := e.run(t, nil, true); err == nil || e.sender.count("a") != 22 || e.sender.count("b")+e.sender.count("c") != 0 {
		t.Fatalf("plain continue: %v, calls %d/%d/%d", err, e.sender.count("a"), e.sender.count("b"), e.sender.count("c"))
	}
	if err := e.router.Continue(context.Background(), owner, "b1", "k3", true, "c"); err != nil {
		t.Fatal(err)
	}
	e.spec.Run, e.spec.Admit = "run-3", "k3"
	if reply, err := e.run(t, nil, true); err != nil || reply != "ok" || e.sender.count("c") != 1 || e.sender.count("b") != 0 {
		t.Fatalf("continue on c: %q %v, calls %d/%d", reply, err, e.sender.count("b"), e.sender.count("c"))
	}
}

// Old TestContinueAfterEveryChannelFailedStartsOver: a run that ends with
// no channel left records its channel among the spent ones; continuing
// starts over from the top with none left out.
func TestContinueAfterEveryChannelFailedStartsOver(t *testing.T) {
	e := newBindEnv(t, "a", "b")
	e.sender.script["a"] = failing(11, 503, overloaded)
	e.sender.script["b"] = failing(11, 503, overloaded)
	_, err := e.run(t, nil, true)
	var ce *CallError
	if !errors.As(err, &ce) || ce.Stop == nil || ce.Stop.Kind != domain.StopAllChannels {
		t.Fatalf("every channel failed: %v", err)
	}
	if s := e.states.route("b1"); s.Channel.ID != "b" || !slices.Equal(s.Failed, []string{hk("a"), hk("b")}) {
		t.Fatalf("end recorded %+v", s)
	}
	// Continued by hand, the recorded chain is taken up: with every
	// channel spent it starts over from the top, A in full.
	e.manual()
	if err := e.router.Continue(context.Background(), owner, "b1", "k2", false, ""); err != nil {
		t.Fatal(err)
	}
	e.spec.Run, e.spec.Admit = "run-2", "k2"
	e.sender.script["a"] = failing(10, 503, overloaded)
	if reply, err := e.run(t, nil, true); err != nil || reply != "ok" || e.sender.count("a") != 22 {
		t.Fatalf("continue: %q %v, a called %d times", reply, err, e.sender.count("a"))
	}
}

// Continue records where a continue starts only when it changes anything,
// and once per admit key.
func TestContinueRecordsTheSwitch(t *testing.T) {
	ctx := context.Background()
	e := newBindEnv(t, "a", "b")
	if err := e.router.Continue(ctx, owner, "b1", "k1", false, ""); err != nil || e.states.saves != 0 {
		t.Fatalf("auto, no switch: %v saves %d", err, e.states.saves)
	}
	if err := e.router.Continue(ctx, owner, "b1", "k1", true, ""); err != nil || e.states.saves != 0 {
		t.Fatalf("switch with nothing recorded: %v saves %d", err, e.states.saves)
	}
	e.states.routes["b1"] = domain.RouteState{Model: "m1", Run: "run-0", Channel: ref("a")}
	if err := e.router.Continue(ctx, owner, "b1", "k2", true, "b"); err != nil {
		t.Fatal(err)
	}
	s := e.states.route("b1")
	if !s.Switch || s.Target != "b" || s.Admit != "k2" || !slices.Equal(s.Failed, []string{hk("a")}) {
		t.Fatalf("switch recorded %+v", s)
	}
	if err := e.router.Continue(ctx, owner, "b1", "k2", true, "b"); err != nil || e.states.saves != 1 {
		t.Fatalf("the same admit again: %v saves %d", err, e.states.saves)
	}
	e.manual()
	e.states.routes["b1"] = domain.RouteState{Model: "m1", Run: "run-0", Channel: ref("a")}
	if err := e.router.Continue(ctx, owner, "b1", "k3", false, ""); err != nil {
		t.Fatal(err)
	}
	if s := e.states.route("b1"); s.Admit != "k3" || !s.Chosen || s.Switch {
		t.Fatalf("plain continue by hand %+v", s)
	}
}

// Old channelChoice: a run switching by itself starts from the top of the
// candidates, whichever channel the branch's last run ended on; the chain
// it records then serves its takeover and a continue by hand.
func TestAutomaticNewRunStartsFromTheTop(t *testing.T) {
	e := newBindEnv(t, "a", "b")
	e.states.routes["b1"] = domain.RouteState{Model: "m1", Run: "run-0", Channel: ref("b"), Failed: []string{hk("a")}}
	if _, err := e.run(t, nil, true); err != nil {
		t.Fatal(err)
	}
	if got := e.sender.channels(); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("sent to %v, want a", got)
	}
	if s := e.states.route("b1"); s.Run != "run-1" || s.Channel.ID != "a" || len(s.Failed) != 0 {
		t.Fatalf("recorded %+v", s)
	}
}

// Old TestChatRunChannelIsTriedFirst and TestChatRunChannelGoneFallsBack:
// a run's recorded channel is tried first, not re-routed; one that can no
// longer serve is announced as left (channel_unavailable) and the call
// goes on from the top, the gone channel making no usage row.
func TestRunChannelTriedFirstOrGone(t *testing.T) {
	e := newBindEnv(t, "a", "b")
	e.states.routes["b1"] = domain.RouteState{Model: "m1", Run: "run-1", Channel: ref("b")}
	if _, err := e.run(t, nil, true); err != nil || !slices.Equal(e.sender.channels(), []string{"b"}) {
		t.Fatalf("recorded channel: %v sent %v", err, e.sender.channels())
	}
	e = newBindEnv(t, "a", "b")
	e.routes.setState("b", domain.StateDisabled)
	e.states.routes["b1"] = domain.RouteState{Model: "m1", Run: "run-1", Channel: ref("b")}
	var log noticeLog
	if _, err := e.run(t, &log, true); err != nil {
		t.Fatal(err)
	}
	_, fallbacks := log.snapshot()
	var gone *domain.ChannelGoneError
	if len(fallbacks) != 1 || fallbacks[0].From != ref("b") || fallbacks[0].To != ref("a") ||
		fallbacks[0].Reason != domain.ReasonChannelUnavailable || !errors.As(fallbacks[0].Err, &gone) {
		t.Fatalf("fallbacks %+v", fallbacks)
	}
	if !slices.Equal(e.usage.events, []string{"begin:a", "finish:a:ok"}) {
		t.Fatalf("usage %v", e.usage.events)
	}
}

// Old TestChatRunChannelGoneWithoutCandidates: with nothing else to call,
// the gone channel is its own failure, not the no-channel one.
func TestRunChannelGoneWithoutCandidates(t *testing.T) {
	e := newBindEnv(t, "a")
	e.routes.setState("a", domain.StateDisabled)
	e.states.routes["b1"] = domain.RouteState{Model: "m1", Run: "run-1", Channel: ref("a")}
	_, err := e.router.Bind(context.Background(), e.spec)
	var ce *CallError
	if !errors.As(err, &ce) || ce.Kind != "" || ce.Class != domain.FailUnavailable ||
		err.Error() != "model call failed (unavailable): provider channel a is no longer available" {
		t.Fatalf("err = %v", err)
	}
}

// A round after the first resolves again, so a channel disabled meanwhile
// is left at once, from the top; the chain stays put otherwise.
func TestBindReresolves(t *testing.T) {
	e := newBindEnv(t, "a", "b", "c")
	e.states.routes["b1"] = domain.RouteState{Model: "m1", Run: "run-1", Channel: ref("b")}
	b, err := e.router.Bind(context.Background(), e.spec)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Release()
	ctx := context.Background()
	for range 2 {
		if _, err := b.Model.Generate(ctx, nil); err != nil {
			t.Fatal(err)
		}
	}
	if e.routes.loads != 2 {
		t.Fatalf("loads = %d, want a fresh resolution per round", e.routes.loads)
	}
	e.routes.setState("b", domain.StateDisabled)
	if _, err := b.Model.Generate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got := e.sender.channels(); !slices.Equal(got, []string{"b", "b", "a"}) {
		t.Fatalf("sent to %v", got)
	}
}

// A call outside a run's branch keeps its chain in memory only.
func TestBindOutsideARunRecordsNothing(t *testing.T) {
	e := newBindEnv(t, "a", "b")
	e.spec.Run, e.spec.Branch = "", ""
	e.sender.script["a"] = failing(11, 503, overloaded)
	if _, err := e.run(t, nil, true); err != nil {
		t.Fatal(err)
	}
	if e.states.saves != 0 || e.sender.count("b") != 1 {
		t.Fatalf("saves %d, b called %d", e.states.saves, e.sender.count("b"))
	}
	if got := e.states.markLog(); !slices.Equal(got, []string{"failed " + hk("a")}) {
		t.Fatalf("health %v", got)
	}
}

func TestBindBeginFailure(t *testing.T) {
	e := newBindEnv(t, "a", "b")
	e.usage.beginErr = errors.New("lease lost")
	if _, err := e.run(t, nil, true); err == nil || err.Error() == "" || len(e.sender.sent) != 0 {
		t.Fatalf("err = %v, sent %d", err, len(e.sender.sent))
	}
}

func TestBindErrors(t *testing.T) {
	ctx := context.Background()
	e := newBindEnv(t, "a")
	spec := e.spec
	spec.Thinking = kernel.ThinkingHigh
	if _, err := e.router.Bind(ctx, spec); err != nil {
		t.Fatalf("a level on a model of no ladder sends nothing: %v", err)
	}
	e.routes.setState("a", domain.StateDisabled)
	_, err := e.router.Bind(ctx, e.spec)
	if !errors.Is(err, domain.ErrNoReadyCandidate) {
		t.Fatalf("no ready: %v", err)
	}
	wantNoChannel(t, err)
	empty := newBindEnv(t)
	_, err = empty.router.Bind(ctx, empty.spec)
	if !errors.Is(err, domain.ErrNoCandidate) {
		t.Fatalf("no candidate: %v", err)
	}
	wantNoChannel(t, err)
}

// wantNoChannel: a route with nothing to call is a final model failure of
// kind no_model_channel (code:chat#6), not a retryable error.
func wantNoChannel(t *testing.T, err error) {
	t.Helper()
	var ce *CallError
	if !errors.As(err, &ce) || ce.FailureKind() != agui.FailureNoModelChannel || ce.Retryable() {
		t.Fatalf("err = %#v, want a CallError of kind no_model_channel", err)
	}
}
