package loop_test

import (
	"context"
	"errors"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/inject"
	"github.com/mochyai/mochy/internal/msg/wire"
	app "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/toolrt"
)

type testPolicyResolver struct {
	prefix     string
	err        error
	calls      int
	jailAtCall int
}

func (r *testPolicyResolver) ResolvePathPolicy(_ context.Context, req toolrt.PathPolicyReq) (*toolrt.PathPolicy, error) {
	r.calls++
	if r.err != nil {
		return nil, r.err
	}
	if req.RunKind == "memory_maintenance" || (r.jailAtCall > 0 && r.calls >= r.jailAtCall) {
		return toolrt.AllowOnlyPaths(toolrt.PathRule{Space: toolrt.PathSpaceCloud, Prefix: r.prefix}), nil
	}
	return nil, nil
}

type countingEpochContrib struct {
	calls int
}

func (c *countingEpochContrib) ContributeEpoch(context.Context, inject.EpochReq) ([]string, error) {
	c.calls++
	return []string{"foreground memory summary"}, nil
}

type countingBoundaryContrib struct {
	calls int
}

func (c *countingBoundaryContrib) Contribute(context.Context, inject.Req) ([]wire.Node, error) {
	c.calls++
	return []wire.Node{{
		Role:  wire.RoleInjection,
		Parts: wire.Parts{wire.Text{Text: "foreground boundary note"}},
	}}, nil
}

func TestLoopWiresPathPolicyFromResolverPerRound(t *testing.T) {
	t.Parallel()
	h := newMemHarness(t,
		// Round 1: resolver returns nil.
		turn{calls: []schema.ToolCall{call("c1", "fetch", "{}")}, stop: "tool_calls"},
		// Round 2: resolver returns an AllowOnly policy dynamically on re-query.
		turn{calls: []schema.ToolCall{call("c2", "write_mem", "{}")}, stop: "tool_calls"},
		turn{text: "done", stop: "stop"},
	)
	resolver := &testPolicyResolver{prefix: ".agents/memories", jailAtCall: 2}
	h.pathPolicy = resolver

	var policies []*toolrt.PathPolicy
	h.tool("fetch", idem, func(_ context.Context, inv toolrt.Invocation) (toolrt.Outcome, error) {
		policies = append(policies, inv.PathPolicy)
		return toolrt.Outcome{
			Result:  &schema.ToolResult{Parts: []schema.ToolOutputPart{{Type: schema.ToolPartTypeText, Text: "external"}}},
			Sources: []wire.SourceID{"web:https://example.com"},
		}, nil
	})
	h.tool("write_mem", idem, func(_ context.Context, inv toolrt.Invocation) (toolrt.Outcome, error) {
		policies = append(policies, inv.PathPolicy)
		if err := inv.PathPolicy.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, "outside/file.md"); !errors.Is(err, toolrt.ErrPathDenied) {
			t.Errorf("round 2 write_mem Check = %v, want ErrPathDenied", err)
		}
		if err := inv.PathPolicy.Check(toolrt.PathSpaceCloud, toolrt.PathWrite, ".agents/memories/global/summary.md"); err != nil {
			t.Errorf("round 2 write_mem Check inside jail = %v, want nil", err)
		}
		return toolrt.Outcome{
			Result: &schema.ToolResult{Parts: []schema.ToolOutputPart{{Type: schema.ToolPartTypeText, Text: "ok"}}},
		}, nil
	})

	res, err := h.drive(t.Context(), false)
	if err != nil || res.Kind != app.Ended {
		t.Fatalf("drive = (%+v, %v), want Ended", res, err)
	}
	if len(policies) != 2 || resolver.calls != 2 {
		t.Fatalf("observed %d tool calls / %d resolver calls, want 2/2", len(policies), resolver.calls)
	}
	if policies[0] != nil {
		t.Fatalf("round 1 policy = %+v, want nil", policies[0])
	}
	if policies[1] == nil {
		t.Fatal("round 2 policy = nil, want AllowOnly policy")
	}
}

func TestLoopPathPolicyResolverFailsClosed(t *testing.T) {
	t.Parallel()
	h := newMemHarness(t,
		turn{calls: []schema.ToolCall{call("c1", "write_mem", "{}")}, stop: "tool_calls"},
		turn{text: "unreachable", stop: "stop"},
	)
	wantErr := errors.New("policy store unavailable")
	h.pathPolicy = &testPolicyResolver{err: wantErr}

	called := false
	h.tool("write_mem", idem, func(context.Context, toolrt.Invocation) (toolrt.Outcome, error) {
		called = true
		return toolrt.Outcome{}, nil
	})

	if _, err := h.drive(t.Context(), false); !errors.Is(err, wantErr) {
		t.Fatalf("drive err = %v, want %v", err, wantErr)
	}
	if called {
		t.Fatal("tool ran despite PathPolicyResolver error")
	}
}

func TestLoopMaintenanceRunUsesMaintenanceWorldAndSkipsEpochContributors(t *testing.T) {
	t.Parallel()
	h := newMemHarness(t,
		turn{calls: []schema.ToolCall{call("c1", "read_mem", "{}")}, stop: "tool_calls"},
		turn{text: "updated", stop: "stop"},
	)
	rootDir := t.TempDir()
	rw, err := execenv.NewRootWorld(rootDir)
	if err != nil {
		t.Fatal(err)
	}
	ec := &countingEpochContrib{}
	bc := &countingBoundaryContrib{}
	h.epochContrib = []inject.EpochContributor{ec}
	h.contrib = []inject.Contributor{bc}
	h.maintenanceWorld = rw
	h.pathPolicy = &testPolicyResolver{prefix: ".agents/memories"}
	h.spec = func(sp *app.AttemptSpec) {
		sp.Kind = "memory_maintenance"
		sp.Maintenance = true
	}

	var gotWorld execenv.World
	var gotPolicy *toolrt.PathPolicy
	h.tool("read_mem", idem, func(_ context.Context, inv toolrt.Invocation) (toolrt.Outcome, error) {
		gotWorld = inv.World
		gotPolicy = inv.PathPolicy
		return toolrt.Outcome{
			Result: &schema.ToolResult{Parts: []schema.ToolOutputPart{{Type: schema.ToolPartTypeText, Text: "ok"}}},
		}, nil
	})

	res, err := h.drive(t.Context(), false)
	if err != nil || res.Kind != app.Ended {
		t.Fatalf("drive = (%+v, %v), want Ended", res, err)
	}
	if ec.calls != 0 {
		t.Fatalf("EpochContributor called %d times on maintenance run, want 0", ec.calls)
	}
	if bc.calls != 0 {
		t.Fatalf("Contributor called %d times on maintenance run, want 0", bc.calls)
	}
	if h.worldResolves() != 0 {
		t.Fatalf("Ports.Worlds.Do called %d times on maintenance run, want 0", h.worldResolves())
	}
	if gotWorld == nil {
		t.Fatal("maintenance tool received nil World, want MaintenanceWorld")
	}
	if gotPolicy == nil {
		t.Fatal("maintenance tool received nil PathPolicy")
	}
	if err := gotPolicy.Check(toolrt.PathSpaceCloud, toolrt.PathRead, "outside/file.md"); !errors.Is(err, toolrt.ErrPathDenied) {
		t.Fatalf("maintenance jail check outside = %v, want ErrPathDenied", err)
	}
}

func TestLoopMaintenanceRunWithoutMaintenanceWorldNeverResolvesBranchWorld(t *testing.T) {
	t.Parallel()
	h := newMemHarness(t,
		turn{calls: []schema.ToolCall{call("c1", "read_mem", "{}")}, stop: "tool_calls"},
		turn{text: "updated", stop: "stop"},
	)
	bc := &countingBoundaryContrib{}
	h.contrib = []inject.Contributor{bc}
	h.worldErr = errors.New("branch world resolver must not be called")
	h.spec = func(sp *app.AttemptSpec) {
		sp.Kind = "memory_maintenance"
		sp.Maintenance = true
	}

	var gotWorld execenv.World
	h.tool("read_mem", idem, func(_ context.Context, inv toolrt.Invocation) (toolrt.Outcome, error) {
		gotWorld = inv.World
		return toolrt.Outcome{
			Result: &schema.ToolResult{Parts: []schema.ToolOutputPart{{Type: schema.ToolPartTypeText, Text: "ok"}}},
		}, nil
	})

	res, err := h.drive(t.Context(), false)
	if err != nil || res.Kind != app.Ended {
		t.Fatalf("drive = (%+v, %v), want Ended", res, err)
	}
	if bc.calls != 0 {
		t.Fatalf("Contributor called %d times on maintenance run, want 0", bc.calls)
	}
	if h.worldResolves() != 0 {
		t.Fatalf("Ports.Worlds.Do called %d times on cloud maintenance run, want 0", h.worldResolves())
	}
	if gotWorld != nil {
		t.Fatalf("cloud maintenance tool received non-nil World %T, want nil", gotWorld)
	}
}
