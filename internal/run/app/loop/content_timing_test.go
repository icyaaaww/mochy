package loop

import (
	"reflect"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/mochyai/mochy/internal/kernel/logicalclock"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/runevent"
)

func TestContentTimingSurvivesRecovery(t *testing.T) {
	clk := logicalclock.New(time.Unix(1000, 0))
	a, events := streamed(t, clk)
	a.chunk(&schema.Message{Role: schema.Assistant, ReasoningContent: "thinking"})
	start := clk.Now().UnixMilli()
	clk.AdvanceTo(clk.Now().Add(8 * time.Minute))
	a.chunk(&schema.Message{Role: schema.Assistant, Content: "answer"})
	end := clk.Now().UnixMilli()
	clk.AdvanceTo(clk.Now().Add(time.Second))
	a.chunk(&schema.Message{Role: schema.Assistant, ToolCalls: []schema.ToolCall{{ID: "c1", Function: schema.FunctionCall{Name: "read"}}}})
	callAt := clk.Now().UnixMilli()
	clk.AdvanceTo(clk.Now().Add(20 * time.Minute))
	a.chunk(&schema.Message{Role: schema.Assistant, ToolCalls: []schema.ToolCall{{ID: "c1", Function: schema.FunctionCall{Arguments: "{}"}}}})
	a.emit(runevent.NewToolCallResult("result", "c1", "done"))
	timing := a.stream.timing
	if timing.Body.Start != start || timing.Body.End != end || timing.Tools["c1"].Start != callAt {
		t.Fatalf("timing includes waiting or missed content: %+v", timing)
	}
	var recovered partialOutput
	for _, event := range events() {
		if err := recovered.apply(event); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(recovered.timing, timing) {
		t.Fatalf("recovery timing %+v, want %+v", recovered.timing, timing)
	}
	// Persistence conversion must retain timing without putting it in model extras.
	n, err := msg.ToWire(nil, msg.Node{Meta: msg.NodeMeta{Timing: timing}, Msg: schema.AssistantMessage("answer", nil)})
	if err != nil {
		t.Fatal(err)
	}
	restored, err := msg.FromWire(nil, n)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(restored.Meta.Timing, timing) {
		t.Fatalf("history timing %+v, want %+v", restored.Meta.Timing, timing)
	}
}
