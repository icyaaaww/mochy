package app

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/redact"
	"github.com/mochyai/mochy/internal/msg/wire"
	loop "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/runevent"
)

func previewField(m map[string]any, k, text string, maxChars int) {
	length := utf8.RuneCountInString(text)
	m[k+"Length"] = length
	m[k+"Truncated"] = length > maxChars
	if length > maxChars {
		text = string([]rune(text)[:maxChars])
	}
	m[k] = text
}

func nodeItems(node wire.Node, outputs bool, n int) []map[string]any {
	if item := noticeItem(node, outputs, n); item != nil {
		return []map[string]any{item}
	}
	ordinal := 0
	var items []map[string]any
	for _, part := range node.Parts {
		m := map[string]any{"id": string(node.ID)}
		switch v := part.(type) {
		case wire.Text:
			m["type"] = string(node.Role) + "_message"
			m["text"] = redact.Secrets(v.Text)
		case wire.ToolCall:
			m["type"], m["call_id"], m["name"] = "tool_call", v.CallID, v.Name
			if node.Origin.Run != "" {
				m["execution_id"] = loop.ExecOf(node.Origin.Run, loop.CallKey{Node: node.ID, Ordinal: ordinal})
			}
			ordinal++
			previewField(m, "arguments", redactToolArgs(v.Args), n)
		case wire.ToolResult:
			m["type"], m["call_id"], m["name"], m["status"] = "tool_result", v.CallID, v.Name, v.Status
			if len(node.Annotations.Sources) > 0 {
				m["sources"] = append([]wire.SourceID(nil), node.Annotations.Sources...)
			}
			if outputs || v.Name == "AskUserQuestion" {
				previewField(m, "output", redact.Secrets(v.Content), n)
				if v.Spill != nil {
					m["output_ref"] = v.Spill
				}
			}
		case wire.Image:
			m["type"], m["mime"] = "image", v.Mime
		case wire.File:
			m["type"], m["name"] = "file", v.Name
		default:
			continue
		}
		items = append(items, m)
	}
	return items
}

func appendProgress(items []map[string]any, cs []execdomain.Chunk, outputs bool, n int) ([]map[string]any, error) {
	if len(cs) == 0 {
		return items, nil
	}
	type itemKey struct{ kind, node, call string }
	seen := map[itemKey]bool{}
	for _, m := range items {
		kind, _ := m["type"].(string)
		node, _ := m["id"].(string)
		call, _ := m["call_id"].(string)
		seen[itemKey{kind, node, call}] = true
	}
	parents := map[string]string{}
	base := len(items)
	indices := map[itemKey]int{}
	texts := map[int]*strings.Builder{}
	for _, c := range cs {
		if c.Kind != execdomain.ChunkData {
			continue
		}
		var e runevent.Event
		if err := json.Unmarshal(c.Payload, &e); err != nil {
			return nil, err
		}
		if round, reset := runevent.ResetRound(e); reset && c.Round >= round {
			items = items[:base]
			clear(indices)
			clear(parents)
			clear(texts)
			continue
		}
		var kind, node, call, field, value string
		switch e.Type {
		case runevent.TextMessageContent:
			kind, node, field, value = "assistant_message", e.MessageID, "text", e.Delta
		case runevent.ToolCallStart, runevent.ToolCallArgs:
			if e.Type == runevent.ToolCallStart {
				parents[e.ToolCallID] = e.ParentID
			}
			kind, node, call, field, value = "tool_call", parents[e.ToolCallID], e.ToolCallID, "arguments", e.Delta
		case runevent.ToolCallResult:
			kind, node, call = "tool_result", e.MessageID, e.ToolCallID
			if outputs || e.ToolName == "AskUserQuestion" {
				field, value = "output", e.Content
			}
		default:
			continue
		}
		key := itemKey{kind, node, call}
		if seen[key] {
			continue
		}
		idx, ok := indices[key]
		if !ok {
			idx = len(items)
			indices[key] = idx
			m := map[string]any{"type": kind, "id": node, "generation": c.Gen, "round": c.Round}
			if e.ToolCallID != "" {
				m["call_id"] = call
			}
			if e.ToolName != "" {
				m["name"] = e.ToolName
			}
			items = append(items, m)
		}
		if field != "" {
			if texts[idx] == nil {
				texts[idx] = new(strings.Builder)
			}
			texts[idx].WriteString(value)
			items[idx][field] = texts[idx].String()
		}
	}
	for _, i := range indices {
		if v, ok := items[i]["text"].(string); ok {
			items[i]["text"] = redact.Secrets(v)
		}
		if v, ok := items[i]["arguments"].(string); ok {
			previewField(items[i], "arguments", redactToolArgs(v), n)
		}
		if v, ok := items[i]["output"].(string); ok {
			previewField(items[i], "output", redact.Secrets(v), n)
		}
	}
	return items, nil
}

// A delivered task report is a user-role message to the model. Its display metadata
// identifies it without matching or classifying arbitrary user text.
func noticeItem(node wire.Node, outputs bool, n int) map[string]any {
	if node.Role != wire.RoleUser || len(node.Display) == 0 {
		return nil
	}
	if !wire.IsNotice(node.Display) {
		var d struct {
			Peer json.RawMessage `json:"session_message"`
		}
		if json.Unmarshal(node.Display, &d) != nil {
			return nil
		}
		if peer := bytes.TrimSpace(d.Peer); len(peer) > 0 && !bytes.Equal(peer, []byte("null")) {
			return sessionMessageItem(node, peer, outputs, n)
		}
		return nil
	}
	type reminderDetails struct {
		Type, Status, Output, Tail, Description string
		TaskID                                  string                 `json:"task_id"`
		MonitorID                               string                 `json:"monitor_id"`
		Exit                                    *int                   `json:"exit"`
		Ref                                     *inboxdomain.OutputRef `json:"output_ref"`
	}
	var d struct {
		Reminder json.RawMessage `json:"system_reminder"`
	}
	var notice reminderDetails
	out := map[string]any{"type": "task_notification", "id": node.ID}
	if json.Unmarshal(node.Display, &d) == nil {
		r := bytes.TrimSpace(d.Reminder)
		if bytes.Equal(r, []byte("true")) {
			// Old items carried the source and status alongside the boolean marker;
			// decode each optional string independently so malformed sibling fields
			// never drop notice classification.
			var legacy struct {
				Source json.RawMessage `json:"source"`
				Status json.RawMessage `json:"status"`
			}
			var src, st string
			if json.Unmarshal(node.Display, &legacy) == nil {
				if json.Unmarshal(legacy.Source, &src) == nil {
					if id, ok := strings.CutPrefix(src, "background_task:"); ok {
						notice.TaskID = id
					}
				}
				if json.Unmarshal(legacy.Status, &st) == nil {
					notice.Status = st
				}
			}
			out["source"] = src
			if outputs {
				notice.Output = noticeText(node)
			}
		} else {
			if json.Unmarshal(r, &notice) != nil {
				notice = reminderDetails{}
			}
			switch notice.Type {
			case "background_task":
			case "background_task_input":
				notice.Status, notice.Output = "running", notice.Tail
			case "monitor":
				// TaskStop takes a monitor's id; its display holds all of its
				// output, and its text is not a task notice's to unwrap.
				notice.TaskID = notice.MonitorID
				out["source"], out["description"] = "monitor", redact.Secrets(notice.Description)
				if outputs && notice.Exit != nil {
					out["exit"] = *notice.Exit
				}
			default:
				if outputs && notice.Output == "" {
					notice.Output = noticeText(node)
				}
			}
		}
	} else if outputs {
		notice.Output = noticeText(node)
	}
	out["task_id"], out["status"] = notice.TaskID, notice.Status
	if outputs {
		previewField(out, "output", redact.Secrets(notice.Output), n)
		if notice.Ref != nil {
			ref := *notice.Ref
			ref.Preview = ""
			ref.Error = redact.Secrets(ref.Error)
			out["output_ref"] = &ref
		}
	}
	return out
}

func sessionMessageItem(node wire.Node, raw json.RawMessage, outputs bool, n int) map[string]any {
	out := map[string]any{"type": "session_message", "id": node.ID}
	var decoded any
	var msgText string
	var fromSource bool
	if json.Unmarshal(raw, &decoded) == nil {
		redacted := redactJSONValue(decoded)
		if obj, ok := redacted.(map[string]any); ok {
			if s, ok := obj["message"].(string); ok {
				msgText = s
				fromSource = true
				// Keep only compact routing metadata in source; the message
				// body itself is exposed via the bounded/paginated text field.
				delete(obj, "message")
			}
		}
		if b, err := json.Marshal(redacted); err == nil {
			out["source"] = json.RawMessage(b)
		} else {
			out["source"] = redacted
		}
	} else {
		msgText = redact.Secrets(string(raw))
		fromSource = true
	}
	if !fromSource && outputs {
		for _, p := range node.Parts {
			if t, ok := p.(wire.Text); ok && t.Text != "" {
				msgText = redact.Secrets(t.Text)
				break
			}
		}
	}
	if msgText != "" && (fromSource || outputs) {
		previewField(out, "text", msgText, n)
	}
	return out
}

func redactToolArgs(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
		var decoded any
		if json.Unmarshal([]byte(trimmed), &decoded) == nil {
			if b, err := json.Marshal(redactJSONValue(decoded)); err == nil {
				return string(b)
			}
		}
	}
	return redact.Secrets(raw)
}

func redactJSONValue(v any) any {
	switch x := v.(type) {
	case string:
		return redact.Secrets(x)
	case []any:
		cp := make([]any, len(x))
		for i := range x {
			cp[i] = redactJSONValue(x[i])
		}
		return cp
	case map[string]any:
		cp := make(map[string]any, len(x))
		for k, val := range x {
			rk := redact.Secrets(k)
			if redact.IsSensitiveKey(k) {
				if val != nil && val != "" {
					cp[rk] = "[REDACTED_SECRET]"
					continue
				}
			}
			cp[rk] = redactJSONValue(val)
		}
		return cp
	default:
		return v
	}
}

func noticeText(node wire.Node) string {
	if len(node.Parts) == 0 {
		return ""
	}
	text, ok := node.Parts[0].(wire.Text)
	if !ok {
		return ""
	}
	return inboxdomain.NoticeBody(text.Text)
}

// Tool executions start only after their assistant node has committed. The
// deterministic execution ID distinguishes repeated provider call IDs across rounds.
func attachTools(items []map[string]any, tools []execapp.SessionTool, outputs bool) {
	if len(tools) == 0 {
		return
	}
	byID := make(map[kernel.ExecID]execapp.SessionTool, len(tools))
	for _, t := range tools {
		byID[t.ID] = t
	}
	for _, m := range items {
		id, ok := m["execution_id"].(kernel.ExecID)
		if !ok {
			continue
		}
		t, ok := byID[id]
		if !ok {
			continue
		}
		m["status"] = t.State
		if outputs {
			m["output"], m["outputTruncated"] = redact.Secrets(t.Output), t.Truncated
			if t.Length != nil {
				m["outputLength"] = *t.Length
			}
		}
	}
}
