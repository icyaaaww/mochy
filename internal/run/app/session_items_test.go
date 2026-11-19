package app

import (
	"encoding/json"
	"testing"

	"github.com/mochyai/mochy/internal/agui"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/kernel"
	loop "github.com/mochyai/mochy/internal/run/domain/loop"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func TestReadSessionResetAndOutputLimit(t *testing.T) {
	node := wire.Node{ID: "committed", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "original"}}}
	cs := []execdomain.Chunk{}
	for _, e := range []agui.Event{
		{Type: agui.TextMessageContent, MessageID: "committed", Delta: "duplicate"},
		{Type: agui.TextMessageContent, MessageID: "live", Delta: "withdrawn"},
		agui.RoundReset(2),
		{Type: agui.ActivitySnapshot, Value: json.RawMessage(`{"message_id":2}`)},
		{Type: agui.TextMessageContent, MessageID: "live", Delta: "new answer"},
		{Type: agui.ToolCallStart, ToolName: "Read", ToolCallID: "read"},
		{Type: agui.ToolCallArgs, ToolCallID: "read", Delta: "你好世界"},
		{Type: agui.ToolCallResult, ToolCallID: "read", Content: "result"},
	} {
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		cs = append(cs, execdomain.Chunk{Round: 2, Gen: 3, Kind: execdomain.ChunkData, Payload: b})
	}
	for _, outputs := range []bool{false, true} {
		items, err := appendProgress(nodeItems(node, outputs, 2), cs, outputs, 2)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 4 || items[1]["text"] != "new answer" || items[2]["arguments"] != "你好" || items[2]["argumentsLength"] != 4 {
			t.Fatalf("items %+v", items)
		}
		out, present := items[3]["output"]
		if present != outputs || present && out != "re" {
			t.Fatalf("output: %+v", items[3])
		}
	}
}

func TestReadSessionReusedWireCallID(t *testing.T) {
	previous := wire.Node{ID: "first", Role: wire.RoleAssistant, Parts: wire.Parts{wire.ToolCall{CallID: "one", Name: "Read", Args: "old"}}}
	result := wire.Node{ID: "old-result", Role: wire.RoleTool, Parts: wire.Parts{wire.ToolResult{CallID: "one", Name: "Read", Content: "old result"}}}
	items := append(nodeItems(previous, true, 50), nodeItems(result, true, 50)...)
	var chunks []execdomain.Chunk
	for _, event := range []agui.Event{
		agui.NewToolCallStart("one", "Read", "first"), agui.NewToolCallArgs("one", "duplicate"), agui.NewToolCallResult("old-result", "one", "duplicate"),
		agui.NewToolCallStart("one", "Read", "second"), agui.NewToolCallArgs("one", "new"), agui.NewToolCallResult("new-result", "one", "fresh result"),
	} {
		body, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		chunks = append(chunks, execdomain.Chunk{Kind: execdomain.ChunkData, Gen: 2, Round: 2, Payload: body})
	}
	got, err := appendProgress(items, chunks, true, 50)
	if err != nil || len(got) != 4 || got[2]["id"] != "second" || got[2]["arguments"] != "new" || got[3]["id"] != "new-result" || got[3]["output"] != "fresh result" {
		t.Fatalf("replay and reused id: %+v, %v", got, err)
	}
}

func TestActiveToolStaysWithOriginalCall(t *testing.T) {
	call := func(id kernel.NodeID) wire.Node {
		return wire.Node{ID: id, Origin: wire.Origin{Run: "run"}, Role: wire.RoleAssistant, Parts: wire.Parts{wire.ToolCall{CallID: "one", Name: "exec_command"}}}
	}
	items := append(nodeItems(call("first"), true, 10), nodeItems(call("second"), true, 10)...)
	items = append(items, nodeItems(wire.Node{ID: "final", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "newer answer"}}}, true, 10)...)
	id := loop.ExecOf("run", loop.CallKey{Node: "first"})
	attachTools(items, []execapp.SessionTool{{ID: id, Call: "one", State: "live", Output: "saved", Truncated: true}}, true)
	if len(items) != 3 || items[0]["output"] != "saved" || items[0]["outputLength"] != nil || items[1]["status"] != nil || items[2]["text"] != "newer answer" {
		t.Fatalf("running tool on wrong item: %+v", items)
	}
}

func TestReadSessionTaskNoticeOutput(t *testing.T) {
	for _, tt := range []struct{ name, display, raw, want, status string }{
		{"completion", `{"system_reminder":{"type":"background_task","task_id":"x","status":"completed","output":"你好世界"}}`, "wrapped stdout", "你好", "completed"},
		{"awaiting input", `{"system_reminder":{"type":"background_task_input","task_id":"x","tail":"password?"}}`, "prompt with output", "pa", "running"},
		{"legacy", `{"system_reminder":true,"source":"background_task:x","status":"failed"}`, "failure", "fa", "failed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			node := wire.Node{ID: "received", Role: wire.RoleUser, Display: json.RawMessage(tt.display), Parts: wire.Parts{wire.Text{Text: tt.raw}}}
			for _, outputs := range []bool{false, true} {
				items := nodeItems(node, outputs, 2)
				if len(items) != 1 || items[0]["type"] != "task_notification" || items[0]["task_id"] != "x" || items[0]["status"] != tt.status || items[0]["text"] != nil {
					t.Fatalf("notice: %+v", items)
				}
				body, present := items[0]["output"]
				if present != outputs || present && (body != tt.want || items[0]["outputTruncated"] != true) {
					t.Fatalf("outputs %t: %+v", outputs, items)
				}
			}
		})
	}
}
