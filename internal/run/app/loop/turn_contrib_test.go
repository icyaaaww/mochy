package loop_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/schema"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/inject"
	"github.com/mochyai/mochy/internal/msg/wire"
	app "github.com/mochyai/mochy/internal/run/app/loop"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	domain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/tool"
)

// turnContrib records every boundary ask: whether it was the run's first and
// the latest user text it saw. It answers the first ask with "run note" and
// each later one with "turn note <n>", n counting asks from 1.
type turnContrib struct {
	mu       sync.Mutex
	firsts   []bool
	lastUser []string
	onAsk    func(first bool)
}

func (c *turnContrib) Contribute(_ context.Context, r inject.Req) ([]wire.Node, error) {
	c.mu.Lock()
	c.firsts = append(c.firsts, r.FirstOfRun)
	c.lastUser = append(c.lastUser, lastUserText(r.Entries))
	n, hook := len(c.firsts), c.onAsk
	c.mu.Unlock()
	if hook != nil {
		hook(r.FirstOfRun)
	}
	text := "run note"
	if !r.FirstOfRun {
		text = fmt.Sprintf("turn note %d", n)
	}
	return []wire.Node{{Role: wire.RoleInjection, Parts: wire.Parts{wire.Text{Text: text}}}}, nil
}

func (c *turnContrib) asks() []bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.firsts)
}

func (c *turnContrib) sawUser(i int) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastUser[i]
}

func lastUserText(entries []wire.PathEntry) string {
	for i := len(entries) - 1; i >= 0; i-- {
		n, ok := entries[i].Entry.(wire.Node)
		if !ok || n.Role != wire.RoleUser {
			continue
		}
		for _, p := range n.Parts {
			if t, ok := p.(wire.Text); ok {
				return t.Text
			}
		}
	}
	return ""
}

func countContent(in []*schema.Message, content string) int {
	n := 0
	for _, m := range in {
		if m.Content == content {
			n++
		}
	}
	return n
}

func toolRound(id string, hook func()) turn {
	return turn{calls: []schema.ToolCall{call(id, "read", "{}")}, stop: "tool_calls", hook: hook}
}

// A user turn that arrives after a tool round asks the contributors once more,
// not as the run's first, and what they give lands right after that turn in
// the next model request; later rounds without a new turn ask nothing.
func TestMidRunUserTurnAsksContributorsOnce(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		h := newHarness(t)
		h.tool("read", idem, reply("file"))
		h.model.turns = []turn{
			toolRound("c1", func() { h.mem.AddInput("late", 5) }),
			toolRound("c2", nil),
			{text: "done", stop: "stop"},
		}
		c := &turnContrib{}
		h.contrib = []inject.Contributor{c}
		h.mustDrive(app.Ended)
		if got, want := c.asks(), []bool{true, false}; !slices.Equal(got, want) {
			t.Fatalf("contributor asks (FirstOfRun) = %v, want %v", got, want)
		}
		if got := c.sawUser(1); got != "late" {
			t.Fatalf("mid-run ask saw latest user turn %q, want %q", got, "late")
		}
		second := render(h.model.input(1))
		if tail := second[len(second)-2:]; !slices.Equal(tail, []string{"user:late", "developer:turn note 2"}) {
			t.Fatalf("second request = %v, want the new turn followed by its note at the tail", second)
		}
		for i := 1; i < 3; i++ {
			if n := countContent(h.model.input(i), "turn note 2"); n != 1 {
				t.Fatalf("request %d %v holds the turn note %d times, want 1", i, render(h.model.input(i)), n)
			}
			if n := countContent(h.model.input(i), "run note"); n != 1 {
				t.Fatalf("request %d %v holds the run note %d times, want 1", i, render(h.model.input(i)), n)
			}
		}
	})
}

// Boundaries that bring no new user turn ask the contributors nothing after
// the run's first.
func TestRoundsWithoutNewUserTurnAskNothing(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		h := newHarness(t, toolRound("c1", nil), toolRound("c2", nil), toolRound("c3", nil),
			turn{text: "done", stop: "stop"})
		h.tool("read", idem, reply("file"))
		c := &turnContrib{}
		h.contrib = []inject.Contributor{c}
		h.mustDrive(app.Ended)
		if got, want := c.asks(), []bool{true}; !slices.Equal(got, want) {
			t.Fatalf("contributor asks (FirstOfRun) = %v, want %v", got, want)
		}
		if n := countContent(h.model.input(3), "run note"); n != 1 {
			t.Fatalf("last request %v holds the run note %d times, want 1", render(h.model.input(3)), n)
		}
	})
}

// Each boundary that claims new user turns asks once, however many turns it
// claims, and a later boundary with another new turn asks again.
func TestEachBoundaryWithNewUserTurnsAsksOnce(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		h := newHarness(t)
		h.tool("read", idem, reply("file"))
		h.model.turns = []turn{
			toolRound("c1", func() { h.mem.AddInput("a", 5); h.mem.AddInput("b", 6) }),
			toolRound("c2", func() { h.mem.AddInput("c", 7) }),
			{text: "done", stop: "stop"},
		}
		c := &turnContrib{}
		h.contrib = []inject.Contributor{c}
		h.mustDrive(app.Ended)
		if got, want := c.asks(), []bool{true, false, false}; !slices.Equal(got, want) {
			t.Fatalf("contributor asks (FirstOfRun) = %v, want %v", got, want)
		}
		if got := c.sawUser(2); got != "c" {
			t.Fatalf("third ask saw latest user turn %q, want %q", got, "c")
		}
		last := render(h.model.input(2))
		if tail := last[len(last)-2:]; !slices.Equal(tail, []string{"user:c", "developer:turn note 3"}) {
			t.Fatalf("third request = %v, want the new turn followed by its note at the tail", last)
		}
	})
}

// A mid-run boundary whose commit is retried after the inputs changed reuses
// the nodes the contributors gave instead of asking them again.
func TestRetriedMidRunBoundaryReusesNodes(t *testing.T) {
	t.Parallel()
	harnessesBoth(t, func(t *testing.T, newHarness harnessFactory) {
		h := newHarness(t)
		h.tool("read", idem, reply("file"))
		h.model.turns = []turn{
			toolRound("c1", func() { h.mem.AddInput("late", 5) }),
			{text: "done", stop: "stop"},
		}
		// The first Tx after the mid-run ask is that boundary's commit.
		var armed, failed atomic.Bool
		c := &turnContrib{onAsk: func(first bool) {
			if !first {
				armed.Store(true)
			}
		}}
		h.contrib = []inject.Contributor{c}
		h.db = hookTx(func(int) error {
			if armed.CompareAndSwap(true, false) {
				failed.Store(true)
				return app.ErrInputsChanged
			}
			return nil
		})
		h.mustDrive(app.Ended)
		if !failed.Load() {
			t.Fatal("the mid-run boundary commit was never failed")
		}
		if got, want := c.asks(), []bool{true, false}; !slices.Equal(got, want) {
			t.Fatalf("contributor asks (FirstOfRun) = %v, want %v", got, want)
		}
		if n := countContent(h.model.input(1), "turn note 2"); n != 1 {
			t.Fatalf("second request %v holds the turn note %d times, want 1", render(h.model.input(1)), n)
		}
	})
}

// A resumed attempt past the run's first round does not ask for user turns
// that were already on the path, and still asks for one that arrives later.
func TestResumedAttemptAsksOnlyForNewUserTurns(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		h := newHarness(t)
		h.tool("read", idem, reply("file"))
		h.model.turns = []turn{
			toolRound("c1", func() { h.mem.AddInput("late", 5) }),
			{hook: func() { cancel(errGiveUp) }, err: errInfra},
		}
		c := &turnContrib{}
		h.contrib = []inject.Contributor{c}
		if _, err := h.drive(ctx, false); !errors.Is(err, errGiveUp) {
			t.Fatalf("first attempt: %v, want %v", err, errGiveUp)
		}
		if got, want := c.asks(), []bool{true, false}; !slices.Equal(got, want) {
			t.Fatalf("first attempt asks (FirstOfRun) = %v, want %v", got, want)
		}
		h.model.turns = []turn{
			toolRound("c2", func() { h.mem.AddInput("later", 6) }),
			{text: "done", stop: "stop"},
		}
		h.mustDrive(app.Ended)
		if got, want := c.asks(), []bool{true, false, false}; !slices.Equal(got, want) {
			t.Fatalf("asks after resume (FirstOfRun) = %v, want %v", got, want)
		}
		if got := c.sawUser(2); got != "later" {
			t.Fatalf("resumed ask saw latest user turn %q, want %q", got, "later")
		}
		resumed := h.model.input(2)
		if n := countContent(resumed, "turn note 2"); n != 1 {
			t.Fatalf("resumed request %v holds the earlier turn note %d times, want 1", render(resumed), n)
		}
		last := render(h.model.input(3))
		if tail := last[len(last)-2:]; !slices.Equal(tail, []string{"user:later", "developer:turn note 3"}) {
			t.Fatalf("last request = %v, want the new turn followed by its note at the tail", last)
		}
	})
}

// A hidden run excludes EveryRun tools, so a boundary contributor gated on an
// EveryRun tool (such as TodoReminder) emits no injection nodes even when a
// user turn is queued mid-run.
func TestMaintenanceRunAsksNoContributorMidRun(t *testing.T) {
	t.Parallel()
	everyRun := tool.Traits{Idempotent: tool.Yes, Yieldable: tool.No, ConcurrentSafe: tool.Yes, EveryRun: true}
	h := newMemHarness(t)
	h.tool("read", idem, reply("file"))
	h.tool("todo_write", everyRun, reply("ok"))
	h.pathPolicy = &testPolicyResolver{prefix: ".agents/memories"}
	h.model.turns = []turn{
		toolRound("c1", func() { h.mem.AddInput("late", 5) }),
		toolRound("c2", nil),
		{text: "done", stop: "stop"},
	}
	var asks int
	h.contrib = []inject.Contributor{contribFunc(func(_ context.Context, r inject.Req) ([]wire.Node, error) {
		asks++
		if !slices.Contains(r.Tools, "todo_write") {
			return nil, nil
		}
		return []wire.Node{{Role: wire.RoleInjection, Parts: wire.Parts{wire.Text{Text: "todo reminder"}}}}, nil
	})}
	h.spec = func(sp *app.AttemptSpec) {
		sp.Hidden = true
		sp.SourceKind = string(agentdomain.RefBuiltin)
		sp.SourceID = rundomain.MaintenancePresetID
	}
	res := h.mustDrive(app.Ended)
	if res.Outcome.Kind != domain.OutcomeDone {
		t.Fatalf("outcome = %+v, want OutcomeDone", res.Outcome)
	}
	if asks == 0 {
		t.Fatal("expected boundary contributor to be consulted on active tools")
	}
	for _, role := range h.roles() {
		if role == string(wire.RoleInjection) {
			t.Fatalf("hidden run with excluded EveryRun tool emitted unexpected injection node")
		}
	}
}

type contribFunc func(context.Context, inject.Req) ([]wire.Node, error)

func (f contribFunc) Contribute(ctx context.Context, r inject.Req) ([]wire.Node, error) {
	return f(ctx, r)
}

// A hidden run with a cloud-only path policy leaves out every EveryRun tool
// and every tool that needs a world, and keeps the rest of its selection; an
// ordinary run keeps them all.
func TestMaintenanceRunToolSetExcludesEveryRunAndWorldTools(t *testing.T) {
	t.Parallel()
	everyRun := tool.Traits{Idempotent: tool.Yes, Yieldable: tool.No, ConcurrentSafe: tool.Yes, EveryRun: true}
	needsWorld := tool.Traits{Idempotent: tool.Yes, Yieldable: tool.No, ConcurrentSafe: tool.Yes, Needs: tool.Needs{World: true}}
	tests := []struct {
		name        string
		maintenance bool
		want        []string
		absent      []string
	}{
		{"hidden cloud-only run", true, []string{"read_mem", "write_mem"}, []string{"ask_user", "task_stdin", "grep_world"}},
		{"ordinary run", false, []string{"read_mem", "write_mem", "ask_user", "task_stdin", "grep_world"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newMemHarness(t, turn{text: "done", stop: "stop"})
			h.tool("read_mem", idem, reply("ok"))
			h.tool("write_mem", idem, reply("ok"))
			h.tool("ask_user", everyRun, reply("ok"))
			h.tool("task_stdin", everyRun, reply("ok"))
			h.tool("grep_world", needsWorld, reply("ok"))
			if tt.maintenance {
				h.pathPolicy = &testPolicyResolver{prefix: ".agents/memories"}
				h.spec = func(sp *app.AttemptSpec) {
					sp.Hidden = true
					sp.SourceKind = string(agentdomain.RefBuiltin)
					sp.SourceID = rundomain.MaintenancePresetID
				}
			}
			h.mustDrive(app.Ended)
			var names []string
			for _, ti := range h.model.toolsAt(0) {
				names = append(names, ti.Name)
			}
			for _, n := range tt.want {
				if !slices.Contains(names, n) {
					t.Errorf("tools sent = %v, want %s among them", names, n)
				}
			}
			for _, n := range tt.absent {
				if slices.Contains(names, n) {
					t.Errorf("tools sent = %v, want no %s", names, n)
				}
			}
		})
	}
}

// A user turn claimed when the run's first boundary is retried, before the
// first round, belongs to the run's start: a later boundary with no new user
// turn asks nothing.
func TestTurnClaimedBeforeFirstRoundAsksNoMore(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		h := newHarness(t, toolRound("c1", nil), turn{text: "done", stop: "stop"})
		h.tool("read", idem, reply("file"))
		h.mem.AddInput("a", 1)
		var queued atomic.Bool
		c := &turnContrib{}
		c.onAsk = func(first bool) {
			if first && queued.CompareAndSwap(false, true) {
				h.mem.AddInput("b", 2)
			}
		}
		h.contrib = []inject.Contributor{c}
		h.mustDrive(app.Ended)
		if got, want := c.asks(), []bool{true}; !slices.Equal(got, want) {
			t.Fatalf("contributor asks (FirstOfRun) = %v, want %v", got, want)
		}
		first := render(h.model.input(0))
		if !slices.Contains(first, "user:b") {
			t.Fatalf("first request = %v, want the turn claimed on the retry", first)
		}
		if n := countContent(h.model.input(1), "run note"); n != 1 {
			t.Fatalf("second request %v holds the run note %d times, want 1", render(h.model.input(1)), n)
		}
	})
}
