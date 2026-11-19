package imports

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/msg"
)

// maxBody bounds one import request, as the old handler did.
const maxBody int64 = 20 << 20

// batchRequest is the old POST /v1/conversation-imports body.
type batchRequest struct {
	Source        string         `json:"source"`
	Conversations []conversation `json:"conversations"`
}

type conversation struct {
	IdempotencyKey  string    `json:"idempotency_key"`
	TargetSessionID string    `json:"target_session_id,omitempty"`
	Title           string    `json:"title,omitempty"`
	Messages        []message `json:"messages"`
}

// message is one eino message with the old message columns.
type message struct {
	Role                     msg.RoleType            `json:"role"`
	Content                  string                  `json:"content"`
	Name                     string                  `json:"name,omitempty"`
	ToolCalls                []msg.ToolCall          `json:"tool_calls,omitempty"`
	ToolCallID               string                  `json:"tool_call_id,omitempty"`
	ToolName                 string                  `json:"tool_name,omitempty"`
	ReasoningContent         string                  `json:"reasoning_content,omitempty"`
	UserInputMultiContent    []msg.MessageInputPart  `json:"user_input_multi_content,omitempty"`
	AssistantGenMultiContent []msg.MessageOutputPart `json:"assistant_gen_multi_content,omitempty"`
	Extra                    map[string]any          `json:"extra,omitempty"`
	Model                    string                  `json:"model,omitempty"`
	AgentID                  string                  `json:"agent_id,omitempty"`
	CreatedAt                *time.Time              `json:"created_at,omitempty"`
}

// decode reads one strict JSON object no larger than maxBody and checks
// the batch bounds, as old decodeConversationImportRequest did.
func decode(w http.ResponseWriter, r *http.Request) (batchRequest, error) {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	var req batchRequest
	if err := dec.Decode(&req); err != nil {
		return req, fmt.Errorf("decode request: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return req, errors.New("request must contain one JSON object")
		}
		return req, fmt.Errorf("decode trailing data: %w", err)
	}
	if strings.TrimSpace(req.Source) == "" || utf8.RuneCountInString(req.Source) > 64 {
		return req, errors.New("source must contain 1 to 64 characters")
	}
	if len(req.Conversations) < 1 || len(req.Conversations) > 100 {
		return req, errors.New("conversations must contain 1 to 100 items")
	}
	total := 0
	for i, c := range req.Conversations {
		if n := utf8.RuneCountInString(c.IdempotencyKey); n < 1 || n > 128 {
			return req, fmt.Errorf("conversations[%d].idempotency_key must contain 1 to 128 characters", i)
		}
		if len(c.Messages) < 1 || len(c.Messages) > 2000 {
			return req, fmt.Errorf("conversations[%d].messages must contain 1 to 2000 items", i)
		}
		total += len(c.Messages)
	}
	if total > 10000 {
		return req, errors.New("batch must contain at most 10000 messages")
	}
	return req, nil
}

// check is old canonicalConversationImport's validation: the roles, the
// pairing of every tool call with exactly one later result, and the extra
// keys the server reserves.
func check(c conversation) error {
	if c.TargetSessionID != "" && c.Title != "" {
		return errors.New("title is only allowed when target_session_id is omitted")
	}
	completed := map[string]bool{}
	var order []string
	for i, m := range c.Messages {
		switch m.Role {
		case "system", "user", "assistant", "tool":
		default:
			return fmt.Errorf("messages[%d].role is invalid", i)
		}
		if m.Role == "tool" {
			if m.ToolCallID == "" {
				return fmt.Errorf("messages[%d].tool_call_id is required for tool messages", i)
			}
			done, ok := completed[m.ToolCallID]
			if !ok {
				return fmt.Errorf("messages[%d].tool_call_id must reference an earlier tool call", i)
			}
			if done {
				return fmt.Errorf("messages[%d].tool_call_id already has a tool result", i)
			}
			completed[m.ToolCallID] = true
		} else if m.ToolCallID != "" || m.ToolName != "" {
			return fmt.Errorf("messages[%d] has tool result fields on a non-tool message", i)
		}
		if len(m.ToolCalls) > 0 && m.Role != "assistant" {
			return fmt.Errorf("messages[%d].tool_calls is only allowed for assistant messages", i)
		}
		for j, tc := range m.ToolCalls {
			if tc.ID == "" {
				return fmt.Errorf("messages[%d].tool_calls[%d].id is required", i, j)
			}
			if _, seen := completed[tc.ID]; seen {
				return fmt.Errorf("messages[%d].tool_calls[%d].id is duplicated", i, j)
			}
			completed[tc.ID] = false
			order = append(order, tc.ID)
		}
		for k := range m.Extra {
			if reserved(strings.ToLower(strings.TrimSpace(k))) {
				return fmt.Errorf("messages[%d].extra.%s is reserved by the server", i, k)
			}
		}
	}
	for _, id := range order {
		if !completed[id] {
			return fmt.Errorf("tool call %q has no tool result", id)
		}
	}
	return nil
}

// reserved reports the extra keys only the server writes: hidden,
// _display, todo_reminder, _reasoning_ms and every server_ or _server
// prefix, compared trimmed and lowercase.
func reserved(k string) bool {
	switch k {
	case "hidden", "_display", "todo_reminder", "_reasoning_ms":
		return true
	}
	return strings.HasPrefix(k, "server_") || strings.HasPrefix(k, "_server")
}
