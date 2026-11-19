package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// An internal run retries and fails over like a run's call, in both
// modes: a channel whose retries all fail hands over to the next. Every
// request has its own usage row under the run's purpose.
func TestInternalRunKeepsProviderFallback(t *testing.T) {
	for _, direct := range []bool{true, false} {
		e := newBindEnv(t, "a", "b")
		e.sender.script["a"] = failing(11, 503, overloaded)
		e.spec.Purpose = "memory_stage1"
		got, err := e.router.RunInternal(context.Background(), []*schema.Message{schema.UserMessage("x")},
			InternalRun{Spec: e.spec, Name: "memory_stage1", Direct: direct})
		if err != nil || len(got) == 0 {
			t.Fatalf("direct=%v: %v", direct, err)
		}
		if ch := e.sender.channels(); ch[len(ch)-1] != "b" || !slices.Contains(ch, "a") {
			t.Fatalf("direct=%v sent %v; want a's retries, then b", direct, ch)
		}
		if ev := e.usage.events; ev[len(ev)-1] != "finish:b:ok" || !slices.Contains(ev, "begin:a") {
			t.Fatalf("direct=%v usage %v", direct, ev)
		}
	}
}

type recordTool struct{ name string }

func (r recordTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: r.name, Desc: r.name}, nil
}
func (r recordTool) InvokableRun(context.Context, string, ...einotool.Option) (string, error) {
	return "", nil
}

// An internal run sees only what it is given: a direct call binds no tools
// and sends its instruction as the only system message; an agent run binds
// exactly its own tools. The request parameters reach the client.
func TestInternalRunUsesOnlyItsOwnConfiguration(t *testing.T) {
	e := newBindEnv(t, "a")
	spec := e.spec
	spec.Effort, spec.Output = "low", &OutputSchema{Name: "codex_output_schema", Schema: json.RawMessage(`{"type":"object"}`)}
	if _, err := e.router.RunInternal(context.Background(), []*schema.Message{schema.UserMessage("in")},
		InternalRun{Spec: spec, Name: "memory_stage1", Instruction: "only this", Direct: true}); err != nil {
		t.Fatal(err)
	}
	in := e.chats.inputs[0]
	if e.chats.tools != 0 || len(in) != 2 || in[0].Role != schema.System || in[0].Content != "only this" {
		t.Fatalf("tools bound %d, input %+v", e.chats.tools, in)
	}
	if c := e.chats.configs[0]; c.Effort != "low" || c.Output == nil || c.Output.Name != "codex_output_schema" {
		t.Fatalf("config %+v", c)
	}
	e = newBindEnv(t, "a")
	if _, err := e.router.RunInternal(context.Background(), []*schema.Message{schema.UserMessage("in")},
		InternalRun{Spec: e.spec, Name: "memory_consolidation", Tools: []einotool.BaseTool{recordTool{"memories.read"}, recordTool{"write_file"}}}); err != nil {
		t.Fatal(err)
	}
	for _, m := range e.chats.inputs[0] {
		if m.Role == schema.System {
			t.Fatal("an agent run without an instruction sent a system message", m.Content)
		}
	}
}

// A direct call is one model call: it takes no tools.
func TestInternalRunRejectsDirectWithTools(t *testing.T) {
	e := newBindEnv(t, "a")
	_, err := e.router.RunInternal(context.Background(), nil, InternalRun{Spec: e.spec, Direct: true, Tools: []einotool.BaseTool{recordTool{"x"}}})
	if !errors.Is(err, ErrDirectWithTools) || len(e.sender.channels()) != 0 {
		t.Fatal(err)
	}
}

// A completed request is charged although a later one is cancelled: its
// usage row is finished before the run returns.
func TestInternalRunUsageSurvivesLaterCancellation(t *testing.T) {
	e := newBindEnv(t, "a")
	if _, err := e.router.RunInternal(context.Background(), []*schema.Message{schema.UserMessage("x")}, InternalRun{Spec: e.spec, Direct: true}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.router.RunInternal(ctx, []*schema.Message{schema.UserMessage("y")}, InternalRun{Spec: e.spec, Direct: true}); err == nil {
		t.Fatal("a cancelled run succeeded")
	}
	if ev := e.usage.events; len(ev) < 2 || ev[0] != "begin:a" || ev[1] != "finish:a:ok" {
		t.Fatalf("usage %v", ev)
	}
}
