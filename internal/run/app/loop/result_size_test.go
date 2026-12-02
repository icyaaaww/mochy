package loop_test

import (
	"context"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	app "github.com/mochyai/mochy/internal/run/app/loop"
	domain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// A tool that bounds its own result and is never spilled may return as
// much as its own limit allows, Read's 120 KiB the largest: the call ends
// with that result whole and the run goes on, as the old tools did. The
// execution's result slot sets no lower bound of its own that would turn
// such a result into a failed run.
func TestLargestUnspilledResultEndsItsCall(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		h := newHarness(t,
			turn{calls: []schema.ToolCall{call("c1", "Read", `{}`)}},
			turn{text: "done", stop: "stop"})
		h.tool("Read", tool.Traits{NoSpill: true, ConcurrentSafe: tool.Yes}, bulk(toolsdomain.MaxReadContent))
		res := h.mustDrive(app.Ended)
		if res.Outcome.Kind != domain.OutcomeDone {
			t.Fatalf("outcome %+v, want done", res.Outcome)
		}
		n, ok := h.toolNodes()["Read"]
		if !ok {
			t.Fatal("no Read result committed")
		}
		if got := n.Msg.Content; got != strings.Repeat("r", toolsdomain.MaxReadContent) {
			t.Fatalf("Read result is %d bytes, want %d", len(got), toolsdomain.MaxReadContent)
		}
	})
}

// A result saved to a file names that file, and the tool that saved it, to
// every later call that sees the result: a web run without the file tools
// may Read exactly the files its web results went to.
func TestSavedResultReachesLaterCalls(t *testing.T) {
	t.Parallel()
	const saved = "/tmp/tool-results/e_fetch.txt"
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		h := newHarness(t,
			turn{calls: []schema.ToolCall{call("c1", "WebFetch", `{}`)}},
			turn{calls: []schema.ToolCall{call("c2", "Read", `{}`)}},
			turn{text: "done", stop: "stop"})
		h.tool("WebFetch", tool.Traits{NoSpill: true, ConcurrentSafe: tool.Yes}, func(context.Context, toolrt.Invocation) (toolrt.Outcome, error) {
			return toolrt.Outcome{Result: &schema.ToolResult{Parts: []schema.ToolOutputPart{{Type: schema.ToolPartTypeText, Text: "preview"}}},
				Spill: &tool.SpillRef{Path: saved, Bytes: 9}}, nil
		})
		var seen tool.ToolName
		h.tool("Read", tool.Traits{NoSpill: true, ConcurrentSafe: tool.Yes}, func(_ context.Context, inv toolrt.Invocation) (toolrt.Outcome, error) {
			seen = inv.Files.SavedBy(saved)
			return toolrt.Outcome{Result: &schema.ToolResult{Parts: []schema.ToolOutputPart{{Type: schema.ToolPartTypeText, Text: "ok"}}}}, nil
		})
		h.mustDrive(app.Ended)
		if seen != "WebFetch" {
			t.Fatalf("Read saw %q as the tool that saved %s, want WebFetch", seen, saved)
		}
	})
}
