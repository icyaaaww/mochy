package loop_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	modelapp "github.com/mochyai/mochy/internal/model/app"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/agui"
	"github.com/mochyai/mochy/internal/execenv"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/inject"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/logicalclock"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	app "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
)

type toolFunc func(ctx context.Context, inv toolrt.Invocation) (toolrt.Outcome, error)

// harness is one branch on a real store (mem) with fake tools and model.
type harness struct {
	t      *testing.T
	mem    *mem
	model  *fakeModel
	tools  []toolrt.Tool
	traits map[string]tool.Traits
	run    map[string]toolFunc
	ids    atomic.Int64

	mu       sync.Mutex
	execs    []string
	aborted  []kernel.ExecID
	worldErr error
	ports    func(*app.Ports)
	// db wraps the store the loop writes through, to fail or observe its
	// Txs.
	db      func(app.Transactor) app.Transactor
	contrib []inject.Contributor
	instr   []inject.Instructor
	system  string
	clock   kernel.Clock
	// spec, when set, adjusts each attempt's spec.
	spec func(*app.AttemptSpec)
	// batches is the send-now registry the driver reads; its own when nil.
	batches *app.Batches
}

// harnessFactory builds the harness of one engine's leg of harnesses.
type harnessFactory func(t *testing.T, turns ...turn) *harness

// harnesses runs fn on each engine, with the factory of that engine's
// harness.
func harnesses(t *testing.T, fn func(*testing.T, harnessFactory)) {
	t.Helper()
	matrix.Fresh(t, migrations, func(t *testing.T, fresh func(*testing.T) store.DB) {
		fn(t, func(t *testing.T, turns ...turn) *harness { return newHarnessOn(t, fresh(t), turns...) })
	})
}

// newMemHarness is a harness on a fresh store of the engine the test run
// selects, for the cases that cannot take both matrix legs.
func newMemHarness(t *testing.T, turns ...turn) *harness {
	return harnessOnMem(t, newMem(t), turns...)
}

func newHarnessOn(t *testing.T, db store.DB, turns ...turn) *harness {
	return harnessOnMem(t, newMemOn(t, db), turns...)
}

// harnessOnMem drives turns on a clock that stands still, so no thought
// takes time: on the wall clock a loaded host times one and sends a
// reasoning_duration the event order tests do not expect. The thinking
// time tests set a clock of their own.
func harnessOnMem(t *testing.T, m *mem, turns ...turn) *harness {
	h := &harness{t: t, mem: m, model: &fakeModel{turns: turns},
		traits: map[string]tool.Traits{}, run: map[string]toolFunc{}, clock: logicalclock.New(time.Unix(1000, 0))}
	h.mem.Seed(msg.Node{ID: "u0", Meta: msg.NodeMeta{Kind: wire.RoleUser}, Msg: schema.UserMessage("hello")})
	return h
}

func (h *harness) tool(name string, tr tool.Traits, fn toolFunc) {
	h.tools = append(h.tools, fakeTool{name: name, traits: tr})
	h.traits[name] = tr
	h.run[name] = fn
}

func reply(text string) toolFunc {
	return func(context.Context, toolrt.Invocation) (toolrt.Outcome, error) {
		return toolrt.Outcome{Result: &schema.ToolResult{Parts: []schema.ToolOutputPart{{Type: schema.ToolPartTypeText, Text: text}}}}, nil
	}
}

func (h *harness) exec(ctx context.Context, inv toolrt.Invocation) (toolrt.Outcome, error) {
	h.mu.Lock()
	h.execs = append(h.execs, inv.Name)
	fn := h.run[inv.Name]
	h.mu.Unlock()
	return fn(ctx, inv)
}

func (h *harness) execCount(name string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, e := range h.execs {
		if e == name {
			n++
		}
	}
	return n
}

func (h *harness) Describe(tool.Selection) ([]toolrt.Tool, map[string]tool.Traits) {
	return h.tools, h.traits
}

func (h *harness) AbortDetached(exec kernel.ExecID) {
	h.mu.Lock()
	h.aborted = append(h.aborted, exec)
	h.mu.Unlock()
}

func (h *harness) abortedExecs() []kernel.ExecID {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]kernel.ExecID(nil), h.aborted...)
}

func (h *harness) Do(context.Context, kernel.BranchID) (execenv.World, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return nil, h.worldErr
}

func (h *harness) Bind(context.Context, modelapp.CallSpec) (modelapp.Bound, error) {
	return modelapp.Bound{Model: h.model}, nil
}

// stores are the loop's stores, its Tx opener wrapped when the test set db.
func (h *harness) stores() app.Stores {
	s := h.mem.stores()
	if h.db != nil {
		s.Tx = h.db(s.Tx)
	}
	return s
}

func (h *harness) driver() *app.Driver {
	p := app.Ports{History: h.mem.d.Stores.Conversation, Inputs: h.mem.d.Stores.Inbox, Settlements: h.mem, Tools: h, Worlds: h,
		Execs: execapp.NewToolExecs(h.mem.d.Exec), Models: h, Attachments: h.mem}
	if h.ports != nil {
		h.ports(&p)
	}
	next := func() kernel.NodeID { return kernel.NodeID(fmt.Sprintf("n%d", h.ids.Add(1))) }
	return app.NewDriver(p, h.stores(), h.contrib, h.exec, app.Options{NewNodeID: next, Clock: h.clock, Registry: h.mem.d.Registry,
		Batches: h.batches, Instructors: h.instr})
}

// drive runs one attempt under a new gen of the branch lease.
func (h *harness) drive(ctx context.Context, canceled bool) (app.DriveResult, error) {
	return h.driveRun(ctx, "r1", canceled)
}

// driveAsync starts drive in the background; wait returns its result.
func (h *harness) driveAsync(ctx context.Context) (wait func() (app.DriveResult, error)) {
	type result struct {
		res app.DriveResult
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := h.drive(ctx, false)
		done <- result{res, err}
	}()
	return func() (app.DriveResult, error) {
		r := <-done
		return r.res, r.err
	}
}

// driveRun runs one attempt of run under a new gen of the branch lease.
func (h *harness) driveRun(ctx context.Context, run kernel.RunID, canceled bool) (app.DriveResult, error) {
	exec := kernel.ExecID("rx" + strings.TrimPrefix(string(run), "r"))
	h.mem.useRun(exec, run, run)
	spec := app.AttemptSpec{Run: run, Exec: exec, Owner: "o1", Tree: "t1", Branch: "b1",
		RootRun: run, RootBranch: "b1", Lease: h.mem.TakeLease(), Canceled: canceled, Config: app.AttemptConfig{Instructions: h.system}}
	if h.spec != nil {
		h.spec(&spec)
	}
	return h.driver().Drive(ctx, app.DriveInput{Spec: spec})
}

func (h *harness) mustDrive(want app.DriveKind) app.DriveResult {
	h.t.Helper()
	res, err := h.drive(h.t.Context(), false)
	if err != nil {
		h.t.Fatalf("Drive: %v", err)
	}
	if res.Kind != want {
		h.t.Fatalf("Drive kind = %s (outcome %+v), want %s", res.Kind, res.Outcome, want)
	}
	return res
}

// results lists the TOOL_CALL_RESULT contents a follower reads now.
func (h *harness) results() []string {
	var out []string
	for _, c := range h.mem.Chunks() {
		if c.Event.Type == agui.ToolCallResult {
			out = append(out, c.Event.Content)
		}
	}
	return out
}

// roles lists the committed path as role:text pairs.
func (h *harness) roles() []string {
	var out []string
	for _, n := range h.mem.Nodes() {
		out = append(out, string(n.Msg.Role)+":"+n.Msg.Content)
	}
	return out
}
