package fakeoai

import "strings"

// Wire shapes of the OpenAI chat completions API, limited to what replies use.

type wireFunction struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments"`
}

type wireToolCall struct {
	Index    *int         `json:"index,omitempty"`
	ID       string       `json:"id,omitempty"`
	Type     string       `json:"type,omitempty"`
	Function wireFunction `json:"function"`
}

type wireMessage struct {
	Role             string         `json:"role,omitempty"`
	Content          *string        `json:"content,omitempty"`
	ReasoningContent string         `json:"reasoning_content,omitempty"`
	ToolCalls        []wireToolCall `json:"tool_calls,omitempty"`
}

type wireChoice struct {
	Index        int          `json:"index"`
	Message      *wireMessage `json:"message,omitempty"`
	Delta        *wireMessage `json:"delta,omitempty"`
	FinishReason *string      `json:"finish_reason"`
}

type wireUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	PromptDetails    struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionDetails struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

type wireCompletion struct {
	ID      string       `json:"id"`
	Object  string       `json:"object"`
	Created int64        `json:"created"`
	Model   string       `json:"model"`
	Choices []wireChoice `json:"choices"`
	Usage   *wireUsage   `json:"usage,omitempty"`
}

type wireError struct {
	Error struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    any    `json:"code"`
	} `json:"error"`
}

const created = 1700000000

func toWireUsage(u *Usage) *wireUsage {
	if u == nil {
		return nil
	}
	w := &wireUsage{PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, TotalTokens: u.TotalTokens}
	w.PromptDetails.CachedTokens = u.CachedTokens
	w.CompletionDetails.ReasoningTokens = u.ReasoningTokens
	return w
}

func strPtr(s string) *string { return &s }

// completion renders a non-streaming reply.
func completion(r Reply, id, model string) wireCompletion {
	msg := &wireMessage{Role: "assistant", Content: strPtr(strings.Join(r.Content, "")),
		ReasoningContent: strings.Join(r.Reasoning, "")}
	for _, tc := range r.ToolCalls {
		msg.ToolCalls = append(msg.ToolCalls, wireToolCall{ID: tc.ID, Type: "function",
			Function: wireFunction{Name: tc.Name, Arguments: tc.fullArguments()}})
	}
	return wireCompletion{ID: id, Object: "chat.completion", Created: created, Model: model,
		Choices: []wireChoice{{Message: msg, FinishReason: strPtr(r.finishReason())}},
		Usage:   toWireUsage(r.Usage)}
}

// chunks renders a streaming reply in order: one role chunk, the reasoning
// pieces, the content pieces, the tool-call argument pieces, the finish chunk,
// and the usage chunk when Usage is set.
func chunks(r Reply, id, model string) []wireCompletion {
	c := func(d *wireMessage, finish *string) wireCompletion {
		return wireCompletion{ID: id, Object: "chat.completion.chunk", Created: created, Model: model,
			Choices: []wireChoice{{Delta: d, FinishReason: finish}}}
	}
	out := []wireCompletion{c(&wireMessage{Role: "assistant", Content: strPtr("")}, nil)}
	for _, p := range r.Reasoning {
		out = append(out, c(&wireMessage{ReasoningContent: p}, nil))
	}
	for _, p := range r.Content {
		out = append(out, c(&wireMessage{Content: strPtr(p)}, nil))
	}
	for i, tc := range r.ToolCalls {
		for j, p := range tc.pieces() {
			w := wireToolCall{Index: &i, Function: wireFunction{Arguments: p}}
			if j == 0 {
				w.ID, w.Type, w.Function.Name = tc.ID, "function", tc.Name
			}
			out = append(out, c(&wireMessage{ToolCalls: []wireToolCall{w}}, nil))
		}
	}
	out = append(out, c(&wireMessage{}, strPtr(r.finishReason())))
	if r.Usage != nil {
		out = append(out, wireCompletion{ID: id, Object: "chat.completion.chunk", Created: created,
			Model: model, Choices: []wireChoice{}, Usage: toWireUsage(r.Usage)})
	}
	return out
}
