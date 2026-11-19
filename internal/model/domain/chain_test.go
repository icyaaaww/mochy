package domain

import (
	"errors"
	"slices"
	"testing"
)

func abc() []Candidate {
	var out []Candidate
	for _, id := range []ChannelID{"A", "B", "C"} {
		out = append(out, Candidate{Channel: id, Upstream: "up-" + string(id), Key: "k" + string(id), Name: "渠道 " + string(id)})
	}
	return out
}

func refOf(c Candidate) ChannelRef { return c.Ref() }

func healthKeys(cs []Candidate, idx ...int) []string {
	var out []string
	for _, i := range idx {
		out = append(out, cs[i].HealthKey())
	}
	slices.Sort(out)
	return out
}

func failedKeys(s Start) []string {
	var out []string
	for k := range s.Failed {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func TestNextFrom(t *testing.T) {
	cs := abc()
	if got := NextFrom(cs, -1, map[string]bool{}); got != 0 {
		t.Fatalf("from the top: %d", got)
	}
	if got := NextFrom(cs, 0, map[string]bool{cs[1].HealthKey(): true}); got != 2 {
		t.Fatalf("past the current and the spent: %d", got)
	}
	if got := NextFrom(cs, 2, map[string]bool{cs[0].HealthKey(): true, cs[1].HealthKey(): true}); got != -1 {
		t.Fatalf("none left: %d", got)
	}
}

// Old channelChoice and newModelSeries: where a call starts. A new run
// switching by itself starts from the top, whatever the branch recorded;
// its own run (taken over), the continue the state was recorded for and a
// manual run start on the recorded channel, with the chain's spent
// channels left out.
func TestStartChain(t *testing.T) {
	cs := abc()
	for _, c := range []struct {
		name   string
		state  *RouteState
		caller Caller
		at     int
		failed []int
		chosen bool
		gone   bool
	}{
		{name: "nothing recorded", caller: Caller{Run: "r2", Model: "m"}, at: 0},
		{name: "a new run switching by itself starts from the top", state: &RouteState{Model: "m", Run: "r1", Channel: refOf(cs[1])},
			caller: Caller{Run: "r2", Model: "m"}, at: 0},
		{name: "another run's chain is not this one's", state: &RouteState{Model: "m", Run: "r1", Channel: refOf(cs[1]),
			Failed: healthKeys(cs, 0)}, caller: Caller{Run: "r2", Model: "m"}, at: 0},
		{name: "another model", state: &RouteState{Model: "other", Run: "r1", Channel: refOf(cs[1])},
			caller: Caller{Run: "r2", Model: "m", Manual: true}, at: 0},
		{name: "own run resumes its chain", state: &RouteState{Model: "m", Run: "r1", Channel: refOf(cs[2]), Failed: healthKeys(cs, 0)},
			caller: Caller{Run: "r1", Model: "m"}, at: 2, failed: []int{0}},
		{name: "own run on a spent channel goes on past it", state: &RouteState{Model: "m", Run: "r1", Channel: refOf(cs[0]),
			Failed: healthKeys(cs, 0)}, caller: Caller{Run: "r1", Model: "m"}, at: 1, failed: []int{0}},
		{name: "manual stays on the last channel", state: &RouteState{Model: "m", Run: "r1", Channel: refOf(cs[1]), Chosen: true},
			caller: Caller{Run: "r2", Model: "m", Manual: true}, at: 1},
		{name: "a plain continue by hand is the user's choice", state: &RouteState{Model: "m", Run: "r1", Admit: "k2",
			Channel: refOf(cs[1]), Chosen: true}, caller: Caller{Run: "r2", Admit: "k2", Model: "m", Manual: true},
			at: 1, chosen: true},
		{name: "recorded channel gone", state: &RouteState{Model: "m", Run: "r1", Channel: ChannelRef{ID: "X", Key: "kX"}},
			caller: Caller{Run: "r1", Model: "m"}, at: 0, gone: true},
		{name: "a gone channel of another run is not announced", state: &RouteState{Model: "m", Run: "r1",
			Channel: ChannelRef{ID: "X", Key: "kX"}}, caller: Caller{Run: "r2", Model: "m"}, at: 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, err := StartChain(cs, c.state, c.caller)
			if err != nil {
				t.Fatal(err)
			}
			if s.At != c.at || s.Chosen != c.chosen || (s.Gone != nil) != c.gone {
				t.Fatalf("start %+v, want at %d chosen %v gone %v", s, c.at, c.chosen, c.gone)
			}
			if got, want := failedKeys(s), healthKeys(cs, c.failed...); !slices.Equal(got, want) {
				t.Fatalf("failed %v, want %v", got, want)
			}
		})
	}
}

// Old TestContinueOnAChannel, TestExcludedChannelIsNeverCalled,
// TestExcludingTheOnlyChannel and TestContinueAfterEveryChannelFailedStartsOver.
func TestStartChainContinue(t *testing.T) {
	cs := abc()
	k := Caller{Run: "r2", Admit: "k2", Model: "m"}
	switched := func(on int, failed []int, target string) *RouteState {
		s := RouteState{Model: "m", Run: "r1", Channel: refOf(cs[on]), Failed: healthKeys(cs, failed...)}
		return s.Switched("k2", target)
	}
	s, err := StartChain(cs, switched(1, []int{0, 2}, "kC"), k)
	if err != nil || s.At != 2 || !s.Chosen || !slices.Equal(failedKeys(s), healthKeys(cs, 0, 1)) {
		t.Fatalf("continue on C: %+v %v", s, err)
	}
	if _, err := StartChain(cs, switched(1, []int{0, 2}, "kZ"), k); !errors.Is(err, ErrUnknownChannel) {
		t.Fatalf("unknown provider: %v", err)
	}
	if _, err := StartChain(cs, switched(1, []int{0, 2}, ""), k); !errors.Is(err, ErrNoOtherChannel) {
		t.Fatalf("switch with every channel spent: %v", err)
	}
	if s, err := StartChain(cs, switched(0, nil, ""), k); err != nil || s.At != 1 || s.Chosen {
		t.Fatalf("switch past A: %+v %v", s, err)
	}
	if _, err := StartChain(cs[:1], switched(0, nil, ""), k); !errors.Is(err, ErrNoOtherChannel) {
		t.Fatalf("switch away from the only channel: %v", err)
	}
	// A branch with no channel recorded starts on the one named.
	if s, err := StartChain(cs, (&RouteState{}).Switched("k2", "kB"), k); err != nil || s.At != 1 || !s.Chosen {
		t.Fatalf("named with nothing recorded: %+v %v", s, err)
	}
	// Every channel failed: continuing starts over from the top.
	all := &RouteState{Model: "m", Run: "r1", Admit: "k2", Channel: refOf(cs[1]), Failed: healthKeys(cs, 0, 1, 2), Chosen: true}
	if s, err := StartChain(cs, all, k); err != nil || s.At != 0 || len(s.Failed) != 0 {
		t.Fatalf("start over: %+v %v", s, err)
	}
}

// Old TestChatRunChannelGoneWithoutCandidates: the recorded channel gone
// with nothing else to call is its own error, not the no-channel one; with
// only spent channels left, the chain starts over on them.
func TestStartChainGone(t *testing.T) {
	cs := abc()[:1]
	st := &RouteState{Model: "m", Run: "r1", Channel: ChannelRef{ID: "X", Key: "kX"}, Failed: healthKeys(cs, 0)}
	var gone *ChannelGoneError
	if _, err := StartChain(nil, st, Caller{Run: "r1", Model: "m"}); !errors.As(err, &gone) || gone.Channel.Key != "kX" {
		t.Fatalf("err = %v", err)
	}
	if _, err := StartChain(nil, nil, Caller{Run: "r1", Model: "m"}); !errors.Is(err, ErrNoReadyCandidate) || errors.As(err, &gone) {
		t.Fatalf("nothing recorded: %v", err)
	}
	s, err := StartChain(cs, st, Caller{Run: "r1", Model: "m"})
	if err != nil || s.At != 0 || len(s.Failed) != 0 || s.Gone == nil {
		t.Fatalf("only spent left: %+v %v", s, err)
	}
}

func TestSwitched(t *testing.T) {
	cs := abc()
	s := RouteState{Model: "m", Run: "r1", Channel: refOf(cs[1]), Failed: healthKeys(cs, 0), Chosen: true}
	got := s.Switched("k2", "kC")
	if !got.Switch || got.Target != "kC" || got.Admit != "k2" || got.Chosen ||
		!slices.Equal(got.Failed, healthKeys(cs, 0, 1)) || got.Channel != refOf(cs[1]) {
		t.Fatalf("Switched = %+v", got)
	}
	if again := got.Switched("k3", ""); !slices.Equal(again.Failed, healthKeys(cs, 0, 1)) {
		t.Fatalf("switched twice: %v", again.Failed)
	}
}
