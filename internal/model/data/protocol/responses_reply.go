package protocol

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"

	"github.com/cloudwego/eino/schema"
	"github.com/openai/openai-go/v3/responses"

	"github.com/mochyai/mochy/internal/model/app"
)

// ordered is the stream's items by output index.
func (s *responsesStream) ordered() []*streamItem {
	out := make([]*streamItem, 0, len(s.byIndex))
	for _, it := range s.byIndex {
		out = append(out, it)
	}
	slices.SortFunc(out, func(a, b *streamItem) int { return cmp.Compare(a.index, b.index) })
	return out
}

// itemDone settles an item from its final form, a done event or the final
// response's output: what of its text and arguments was not delivered yet
// goes out, and it takes its place in the skeleton.
func (s *responsesStream) itemDone(index int64, u responses.ResponseOutputItemUnion) {
	it := s.item(index)
	if it.done {
		return
	}
	if it.item.Type == "" {
		it.item.Type = u.Type
	}
	if it.item.ID == "" {
		it.item.ID = u.ID
	}
	if u.ID != "" {
		s.byID[u.ID] = index
	}
	it.item.Status = u.Status
	switch u.Type {
	case itemMessage:
		it.known, it.item.Content = true, nil
		if u.Phase != "" {
			it.item.Phase = string(u.Phase)
		}
		for i, c := range u.Content {
			text := c.Text
			if c.Type == contentRefusal {
				text = c.Refusal
			}
			it.item.Content = append(it.item.Content, responsesContent{Type: c.Type, Text: text})
			s.final(index, fieldContent, fmt.Sprint("c", i), text)
			s.citations(c)
		}
	case itemReasoning:
		it.known, it.item.Summary = true, nil
		for i, sm := range u.Summary {
			it.item.Summary = append(it.item.Summary, sm.Text)
			s.final(index, fieldReasoning, fmt.Sprint("s", i), sm.Text)
		}
		it.item.Encrypted = u.EncryptedContent
	case itemFunctionCall:
		it.known = true
		announced := it.call >= 0
		if it.callID == "" {
			it.callID = u.CallID
		}
		late := it.name == "" && u.Name != ""
		if it.name == "" {
			it.name = u.Name
		}
		s.startCall(it)
		if announced && late {
			s.send(&schema.Message{Role: schema.Assistant, ToolCalls: []schema.ToolCall{{Index: &it.call, Type: "function",
				Function: schema.FunctionCall{Name: it.name}}}})
		}
		s.argsFinal(index, u.Arguments.OfString)
	case itemWebSearch:
		if !s.searching {
			s.ignore(it, u.Type)
			break
		}
		s.searchItem(u)
	default:
		s.ignore(it, u.Type)
	}
	it.settled = it.known
	it.done = true
	s.flush()
}

// ignore logs an output item of a type nobody asked for, once.
func (s *responsesStream) ignore(it *streamItem, typ string) {
	it.known = false
	if !it.warned {
		it.warned = true
		slog.Warn("protocol: responses output item of an unrequested type is ignored", "type", typ)
	}
}

// terminal ends the reply on its final response. Items the stream did not
// finish are settled from the response's output, and anything still
// waiting is delivered. A completed reply ends with its usage, finish
// reason and skeleton; an incomplete one with its usage and a cut-short
// reason, or as an interruption when the reason is not one the loop knows;
// a failed one delivers its usage and fails with the upstream's code.
func (s *responsesStream) terminal(r responses.Response, status string) error {
	if s.reqID == "" {
		s.reqID = r.ID
	}
	for i, u := range r.Output {
		at := int64(i)
		if known, ok := s.byID[u.ID]; u.ID != "" && ok {
			at = known
		}
		s.itemDone(at, u)
	}
	for _, it := range s.byIndex {
		it.done = true
	}
	s.flush()
	var usage *schema.TokenUsage
	if r.JSON.Usage.Valid() {
		var err error
		if usage, err = responsesUsage(r.Usage); err != nil {
			return err
		}
	}
	end := &schema.Message{Role: schema.Assistant, ResponseMeta: &schema.ResponseMeta{Usage: usage}}
	var err error
	switch status {
	case "completed":
		end.ResponseMeta.FinishReason = s.finishReason()
		if items, ok := s.skeleton(); ok {
			end.Extra = map[string]any{responsesItemsKey: responsesItems{Items: items}}
		}
	case "incomplete":
		switch r.IncompleteDetails.Reason {
		case "max_output_tokens":
			end.ResponseMeta.FinishReason = "length"
		case "content_filter":
			end.ResponseMeta.FinishReason = "content_filter"
		default:
			err = fmt.Errorf("protocol: response incomplete: %s", r.IncompleteDetails.Reason)
		}
	case "failed":
		err = upstreamError("response failed", string(r.Error.Code), r.Error.Message)
	default:
		if r.Error.Code != "" || r.Error.Message != "" {
			err = upstreamError("response failed", string(r.Error.Code), r.Error.Message)
		} else {
			err = fmt.Errorf("protocol: response ended with status %q", status)
		}
	}
	if err == nil && (s.search.Calls > 0 || len(s.search.Cited) > 0) {
		if end.Extra == nil {
			end.Extra = map[string]any{}
		}
		end.Extra[responsesSearchKey] = s.search
	}
	s.send(end)
	return err
}

// finishReason is tool_calls when the reply called a tool, refusal when it
// only refused, else stop.
func (s *responsesStream) finishReason() string {
	if s.calls > 0 {
		return "tool_calls"
	}
	refused, answered := s.refused, s.answered
	for _, it := range s.byIndex {
		for _, c := range it.item.Content {
			switch {
			case c.Text == "":
			case c.Type == contentRefusal:
				refused = true
			default:
				answered = true
			}
		}
	}
	if refused && !answered {
		return "refusal"
	}
	return "stop"
}

// skeleton is the known items in output order, when each was settled: a
// reply whose final form of some item never arrived keeps no skeleton, and
// the next turn sends back what was shown instead of a hollow item.
func (s *responsesStream) skeleton() ([]responsesItem, bool) {
	var out []responsesItem
	for _, it := range s.ordered() {
		if !it.known {
			continue
		}
		if !it.settled {
			return nil, false
		}
		out = append(out, it.item)
	}
	return out, len(out) > 0
}

// errUsageRange is a token count outside the integer range: the count
// cannot be billed, so the reply fails as broken.
var errUsageRange = errors.New("protocol: responses usage count is outside the integer range")

// responsesUsage is a reply's usage. The SDK decodes a count beyond the
// int64 range into a wrapped value it still reports valid, so each count
// is read from its raw JSON; one out of range fails the reply. Counts below
// zero, which no upstream may report, are left at zero.
func responsesUsage(u responses.ResponseUsage) (*schema.TokenUsage, error) {
	var bad bool
	n := func(raw string, v int64) int {
		if raw != "" && raw != "null" {
			if _, err := strconv.ParseInt(raw, 10, 64); err != nil {
				bad = true
			}
		}
		return int(max(v, 0))
	}
	out := &schema.TokenUsage{
		PromptTokens: n(u.JSON.InputTokens.Raw(), u.InputTokens),
		PromptTokenDetails: schema.PromptTokenDetails{
			CachedTokens:     n(u.InputTokensDetails.JSON.CachedTokens.Raw(), u.InputTokensDetails.CachedTokens),
			CacheWriteTokens: n(u.InputTokensDetails.JSON.CacheWriteTokens.Raw(), u.InputTokensDetails.CacheWriteTokens)},
		CompletionTokens: n(u.JSON.OutputTokens.Raw(), u.OutputTokens),
		CompletionTokensDetails: schema.CompletionTokensDetails{
			ReasoningTokens: n(u.OutputTokensDetails.JSON.ReasoningTokens.Raw(), u.OutputTokensDetails.ReasoningTokens)},
		TotalTokens: n(u.JSON.TotalTokens.Raw(), u.TotalTokens),
	}
	if bad {
		return nil, errUsageRange
	}
	return out, nil
}

// responseMessage is a non-streamed reply as one message, through the same
// settling as a stream's end. A reply that failed after billing reports its
// usage with the error, for the attempt to settle once.
func responseMessage(r *responses.Response, searching bool) (*schema.Message, error) {
	var chunks []*schema.Message
	s := newResponsesStream(func(m *schema.Message) bool { chunks = append(chunks, m); return true }, searching)
	err := s.terminal(*r, string(r.Status))
	out, cerr := schema.ConcatMessages(chunks)
	if cerr != nil {
		return nil, fmt.Errorf("protocol: responses reply does not join: %w", cerr)
	}
	if err != nil {
		u := schema.TokenUsage{}
		if out.ResponseMeta != nil && out.ResponseMeta.Usage != nil {
			u = *out.ResponseMeta.Usage
		}
		return nil, &app.UsageError{Usage: u, Err: err}
	}
	return out, nil
}
