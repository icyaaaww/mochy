package delegatetool

import (
	"context"
	"fmt"
	"strings"
	"testing"

	executionapp "github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
)

// parentOnly holds a top-level run without a delegation source. Other
// operations panic on the embedded store: checking an intent writes nothing.
type parentOnly struct {
	runapp.RunStore
	run domain.Record
}

func (s parentOnly) Get(context.Context, kernel.RunID) (domain.Record, error) {
	return s.run, nil
}

func (s parentOnly) Origin(context.Context, kernel.BranchID) (*executionapp.SubagentOrigin, error) {
	return nil, nil
}

// The old Agent tool refused a sub-agent whose encoded task passed 1 MiB,
// before anything was started: the call's own result is the old text with
// the encoded size and the limit. Exactly 1 MiB is still accepted.
func TestIntentOverTheLimitIsRefusedBeforeAnyRun(t *testing.T) {
	const limit = 1 << 20
	// {"task":"<prompt>","title":"t"} around a prompt of plain bytes.
	const frame = len(`{"task":"","title":"t"}`)
	ctx := context.Background()
	sc := toolrt.Scope{Owner: "u1", Run: "parent",
		Selection: tool.Selection{Mode: "agent", Groups: []string{"agent"}}}
	cat, err := toolsapp.RegisterTools(ctx, toolsapp.Deps{},
		[]toolrt.Tool{New(runapp.NewDelegations(parentOnly{run: domain.Record{ID: "parent", Owner: "u1"}}, nil))})
	if err != nil {
		t.Fatal(err)
	}
	call := func(promptBytes int) toolrt.Outcome {
		t.Helper()
		args := fmt.Sprintf(`{"description":"t","prompt":%q}`, strings.Repeat("a", promptBytes))
		o, err := cat.Execute(ctx, toolrt.Invocation{Name: Name, Scope: sc, Args: args})
		if err != nil {
			t.Fatal(err)
		}
		return o
	}

	if o := call(limit - frame); o.IsError || o.Deferred == nil || o.Deferred.Kind != tool.DeferDelegation {
		t.Fatalf("a task of exactly the limit: %+v", o)
	}
	o := call(limit - frame + 1)
	want := fmt.Sprintf(`{"error":"sub-agent prompt is too large (%d bytes; limit %d)"}`, limit+1, limit)
	if !o.IsError || o.Deferred != nil || o.Result == nil || len(o.Result.Parts) != 1 || o.Result.Parts[0].Text != want {
		t.Fatalf("a task one byte over: %+v", o)
	}
}
