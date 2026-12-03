package loop_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/cloudwego/eino/schema"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	app "github.com/mochyai/mochy/internal/run/app/loop"
	domain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/toolrt"
)

// seedRounds commits n earlier rounds of run r1, each after a user turn.
func seedRounds(h *harness, n int) {
	var ns []msg.Node
	for i := range n {
		ns = append(ns, msg.Node{ID: kernel.NodeID(fmt.Sprintf("sa%d", i)), Meta: msg.NodeMeta{Kind: wire.RoleAssistant, Origin: wire.Origin{Run: "r1"}},
			Msg: schema.AssistantMessage("old", nil)},
			msg.Node{ID: kernel.NodeID(fmt.Sprintf("su%d", i)), Meta: msg.NodeMeta{Kind: wire.RoleUser}, Msg: schema.UserMessage("more")})
	}
	h.mem.Seed(ns...)
}

func TestBudget(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		t.Run("exhausted before a call", func(t *testing.T) {
			h := newHarness(t)
			seedRounds(h, domain.MaxRounds)
			res := h.mustDrive(app.Ended)
			if res.Outcome.Kind != domain.OutcomeBudgetExhausted || h.model.calls() != 0 {
				t.Fatalf("outcome %+v after %d model calls", res.Outcome, h.model.calls())
			}
		})
		t.Run("last round runs its tools then ends", func(t *testing.T) {
			h := newHarness(t, turn{calls: []schema.ToolCall{call("r", "read", "{}")}, stop: "tool_calls"})
			h.tool("read", idem, reply("file"))
			seedRounds(h, domain.MaxRounds-1)
			res := h.mustDrive(app.Ended)
			if res.Outcome.Kind != domain.OutcomeBudgetExhausted || res.Outcome.Failure != runevent.FailureBudgetExhausted {
				t.Fatalf("outcome = %+v", res.Outcome)
			}
			if h.model.calls() != 1 || h.execCount("read") != 1 {
				t.Fatalf("model %d, read %d", h.model.calls(), h.execCount("read"))
			}
		})
	})
}

func TestModelErrors(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		h := newHarness(t, turn{err: modelFailure{kind: runevent.FailureRateLimited}})
		res := h.mustDrive(app.Ended)
		if res.Outcome.Kind != domain.OutcomeFailed || res.Outcome.Failure != runevent.FailureRateLimited || res.Outcome.Anchor != "u0" {
			t.Fatalf("outcome = %+v", res.Outcome)
		}
		h = newHarness(t, turn{err: errInfra})
		if _, err := h.drive(context.Background(), false); !errors.Is(err, errInfra) {
			t.Fatalf("an infrastructure error must return for retry, got %v", err)
		}
		if len(h.mem.Nodes()) != 1 {
			t.Fatal("a failed call committed a round")
		}
	})
}

// Input that lands during the run's last model call, one that ends the
// turn, is no longer the run's: the run ends without another call and the
// item stays pending for the wake run its end opens.
func TestInputDuringLastCallWaitsForWakeRun(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		var h *harness
		h = newHarness(t, turn{text: "first", stop: "stop", hook: func() { h.mem.AddInput("late", 5) }}, turn{text: "second", stop: "stop"})
		h.mustDrive(app.Ended)
		want := []string{"user:hello", "assistant:first"}
		if got := h.roles(); !slices.Equal(got, want) || h.model.calls() != 1 {
			t.Fatalf("history = %v, model calls %d; want %v after one call", got, h.model.calls(), want)
		}
		pending, err := h.mem.d.Stores.Inbox.Claimable(t.Context(), h.mem.branch, inboxdomain.RoundBoundary)
		if err != nil || len(pending) != 1 {
			t.Fatalf("pending = %v, %v; want the late item", pending, err)
		}
	})
}

func TestNormalizedCallIDs(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		h := newHarness(t, turn{calls: []schema.ToolCall{call("", "read", "{}"), call("", "read", "{}")}, stop: "tool_calls"}, turn{text: "ok", stop: "stop"})
		h.tool("read", idem, reply("file"))
		h.mustDrive(app.Ended)
		ns := h.mem.Nodes()
		a := ns[1]
		for i, c := range a.Msg.ToolCalls {
			if want := domain.DerivedID(domain.CallKey{Node: a.ID, Ordinal: i}); c.ID != want {
				t.Fatalf("call %d id %q, want %q", i, c.ID, want)
			}
		}
		if ns[2].Msg.ToolCallID == ns[3].Msg.ToolCallID || h.execCount("read") != 2 {
			t.Fatalf("results %q %q, read ran %d", ns[2].Msg.ToolCallID, ns[3].Msg.ToolCallID, h.execCount("read"))
		}
	})
}

func TestUnknownToolGetsErrorResult(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		h := newHarness(t, turn{calls: []schema.ToolCall{call("x", "nope", "{}")}, stop: "tool_calls"}, turn{text: "sorry", stop: "stop"})
		h.mustDrive(app.Ended)
		if got := h.roles(); got[2] != "tool:"+app.TextUnknownTool || !h.mem.Nodes()[2].Meta.IsError {
			t.Fatalf("history = %v", got)
		}
	})
}

func TestDrainYieldsAtBoundary(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		h := newHarness(t, turn{text: "never", stop: "stop"})
		drain := make(chan struct{})
		close(drain)
		spec := app.AttemptSpec{Run: "r1", Exec: "rx1", Owner: "o1", Tree: "t1", Branch: "b1", RootRun: "r1", Lease: h.mem.TakeLease()}
		res, err := h.driver().Drive(context.Background(), app.DriveInput{Spec: spec, Drain: drain})
		if err != nil || res.Kind != app.Yielded || h.model.calls() != 0 || len(h.mem.Nodes()) != 1 {
			t.Fatalf("drive = %+v, %v; model calls %d", res, err, h.model.calls())
		}
	})
}

// A drain while a tool runs: its result is committed and shown after the
// last commit, then the attempt yields. A reader of the next gen still
// sees it, and the next gen does not run the tool again.
func TestYieldKeepsResultShownAfterCommit(t *testing.T) {
	t.Parallel()
	harnessesBoth(t, func(t *testing.T, newHarness harnessFactory) {
		h := newHarness(t, turn{calls: []schema.ToolCall{call("c1", "read", "{}")}, stop: "tool_calls"})
		drain := make(chan struct{})
		h.tool("read", idem, func(ctx context.Context, inv toolrt.Invocation) (toolrt.Outcome, error) {
			close(drain)
			return reply("file")(ctx, inv)
		})
		spec := app.AttemptSpec{Run: "r1", Exec: "rx1", Owner: "o1", Tree: "t1", Branch: "b1", RootRun: "r1", Lease: h.mem.TakeLease()}
		res, err := h.driver().Drive(context.Background(), app.DriveInput{Spec: spec, Drain: drain})
		if err != nil || res.Kind != app.Yielded {
			t.Fatalf("drive = %+v, %v", res, err)
		}
		h.model.turns = []turn{{text: "done", stop: "stop"}}
		h.mustDrive(app.Ended)
		if got := h.results(); !slices.Equal(got, []string{"file"}) {
			t.Fatalf("results on the stream = %v, want [file]", got)
		}
		if h.execCount("read") != 1 {
			t.Fatalf("read ran %d times", h.execCount("read"))
		}
	})
}
