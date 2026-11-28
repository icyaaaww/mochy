package protocol

import (
	"github.com/cloudwego/eino/schema"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/responses"
)

// responsesItemsKey is the Extra key holding a Responses reply's output
// items, in output order, for a stateless next turn to send back as they
// came: reasoning with its encrypted content, each message with its phase
// and typed content, each function call by its place among the reply's
// calls. It is runtime-only (RegisterExtras): no client reads it.
const responsesItemsKey = "openai_responses_items"

// responsesItems is the value stored under responsesItemsKey.
type responsesItems struct {
	Items []responsesItem `json:"items"`
}

// responsesItem is one output item. Type is reasoning, message or
// function_call; the other fields belong to the types that name them.
type responsesItem struct {
	Type   string `json:"type"`
	ID     string `json:"id,omitempty"`
	Status string `json:"status,omitempty"`
	// Reasoning: its summary texts and the encrypted state.
	Summary   []string `json:"summary,omitempty"`
	Encrypted string   `json:"encrypted_content,omitempty"`
	// Message: phase and content, each output_text or refusal.
	Phase   string             `json:"phase,omitempty"`
	Content []responsesContent `json:"content,omitempty"`
	// Function call: its index among the message's ToolCalls; the name,
	// arguments and call id sent back are the committed call's.
	Call *int `json:"call,omitempty"`
}

type responsesContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

const (
	itemReasoning    = "reasoning"
	itemMessage      = "message"
	itemFunctionCall = "function_call"
	contentRefusal   = "refusal"
	contentText      = "output_text"
)

// storedItems is the skeleton an assistant message carries, if any. The
// value is what the row set on a fresh reply or what history decoded; a
// message from another endpoint arrives without it (originModel).
func storedItems(m *schema.Message) ([]responsesItem, bool) {
	v, ok := m.Extra[responsesItemsKey].(responsesItems)
	return v.Items, ok && len(v.Items) > 0
}

// assistantItems is an assistant message as input items. With its
// skeleton, each item goes back as it came, calls taken from the
// committed ToolCalls by their index so each pairs with its result; calls
// the skeleton does not name follow. Without one, only what was shown goes
// back: the text as an assistant message and the calls; reasoning, which
// cannot be replayed without its encrypted state, is left out.
func assistantItems(m *schema.Message) []responses.ResponseInputItemUnionParam {
	var out []responses.ResponseInputItemUnionParam
	used := make([]bool, len(m.ToolCalls))
	if items, ok := storedItems(m); ok {
		for _, it := range items {
			switch it.Type {
			case itemReasoning:
				out = append(out, reasoningItem(it))
			case itemMessage:
				out = append(out, messageItem(it))
			case itemFunctionCall:
				if it.Call != nil && *it.Call >= 0 && *it.Call < len(m.ToolCalls) && !used[*it.Call] {
					used[*it.Call] = true
					out = append(out, callItem(m.ToolCalls[*it.Call], it.ID))
				}
			}
		}
	} else if text := plainText(m); text != "" {
		out = append(out, easyMessage(responses.EasyInputMessageRoleAssistant, text, ""))
	}
	for i, tc := range m.ToolCalls {
		if !used[i] {
			out = append(out, callItem(tc, ""))
		}
	}
	return out
}

// reasoningItem replays a reasoning item. Summary and content go as lists
// even when empty; an empty id is left out (the SDK would send "").
func reasoningItem(it responsesItem) responses.ResponseInputItemUnionParam {
	r := &responses.ResponseReasoningItemParam{ID: it.ID, Summary: []responses.ResponseReasoningItemSummaryParam{}}
	for _, s := range it.Summary {
		r.Summary = append(r.Summary, responses.ResponseReasoningItemSummaryParam{Text: s})
	}
	if it.Encrypted != "" {
		r.EncryptedContent = param.NewOpt(it.Encrypted)
	}
	if it.ID == "" {
		r.SetExtraFields(map[string]any{"id": param.Omit})
	}
	return responses.ResponseInputItemUnionParam{OfReasoning: r}
}

// messageItem replays a message item: as the output message it was when
// its id and status are known, else as an assistant message keeping its
// phase.
func messageItem(it responsesItem) responses.ResponseInputItemUnionParam {
	if it.ID == "" || it.Status == "" {
		var text string
		for _, c := range it.Content {
			text += c.Text
		}
		return easyMessage(responses.EasyInputMessageRoleAssistant, text, responses.EasyInputMessagePhase(it.Phase))
	}
	msg := &responses.ResponseOutputMessageParam{ID: it.ID, Status: responses.ResponseOutputMessageStatus(it.Status),
		Phase: responses.ResponseOutputMessagePhase(it.Phase), Content: []responses.ResponseOutputMessageContentUnionParam{}}
	for _, c := range it.Content {
		if c.Type == contentRefusal {
			msg.Content = append(msg.Content, responses.ResponseOutputMessageContentUnionParam{OfRefusal: &responses.ResponseOutputRefusalParam{Refusal: c.Text}})
			continue
		}
		msg.Content = append(msg.Content, responses.ResponseOutputMessageContentUnionParam{OfOutputText: &responses.ResponseOutputTextParam{
			Text: c.Text, Annotations: []responses.ResponseOutputTextAnnotationUnionParam{}}})
	}
	return responses.ResponseInputItemUnionParam{OfOutputMessage: msg}
}

// callItem replays a function call. A call that streamed no arguments sends
// an empty object, the form the API accepts.
func callItem(tc schema.ToolCall, id string) responses.ResponseInputItemUnionParam {
	args := tc.Function.Arguments
	if args == "" {
		args = "{}"
	}
	c := &responses.ResponseFunctionToolCallParam{CallID: tc.ID, Name: tc.Function.Name, Arguments: args}
	if id != "" {
		c.ID = param.NewOpt(id)
	}
	return responses.ResponseInputItemUnionParam{OfFunctionCall: c}
}
