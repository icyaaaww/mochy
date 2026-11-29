package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/cloudwego/eino/schema"
)

// claudeStream turns Messages API events into message chunks: text into
// Content, thinking into ReasoningContent (two blocks' text joined by a
// blank line), tool_use blocks into ToolCalls indexed by their order in
// the reply. Text and arguments go out as they arrive. The reply is whole
// at the first stop reason, which carries the finish reason and, once,
// what its thinking needs to go back (claudeReplay); reading goes on to
// the stream's end, for later usage or an error.
type claudeStream struct {
	emit func(*schema.Message)
	// searching: the request attached the web search, so its blocks are
	// expected output; elsewhere they are output nobody asked for.
	searching bool
	reqID     string
	blocks    map[int64]*claudeBlockState
	calls     int
	// shown: ReasoningContent has text, so the next block's starts with a
	// blank line.
	shown bool
	// lost: something of the reply did not reach its blocks as it came
	// (a block or delta skipped, a block overwritten, citations, bytes that
	// history replaces), so its thinking cannot go back unchanged.
	lost bool
	// thought: a thinking or redacted thinking block started, even one a
	// later start replaced, so a reply that lost it is still known to
	// have thought.
	thought bool
	settled bool
	search  []claudeSearchResult
}

// claudeBlockState is one block as it streams, by its index.
type claudeBlockState struct {
	kind string
	text strings.Builder
	sig  strings.Builder
	data string
	// call is a tool_use block's index among the reply's calls, -1 for
	// other blocks; sent reports arguments already delivered.
	call int
	sent bool
}

func newClaudeStream(emit func(*schema.Message), searching bool, reqID string) *claudeStream {
	return &claudeStream{emit: emit, searching: searching, reqID: reqID, blocks: map[int64]*claudeBlockState{}}
}

func (s *claudeStream) whole() bool { return s.settled }

// handle applies one event. It returns end at the stream's stop and an
// error for an event that ends the call.
func (s *claudeStream) handle(data []byte) (end bool, err error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return false, nil
	}
	// The SDK's decoder keeps invalid UTF-8 inside strings; history
	// cannot store it, so it becomes U+FFFD here, as encoding/json does.
	if clean := bytes.ToValidUTF8(data, []byte("�")); !bytes.Equal(clean, data) {
		data, s.lost = clean, true
	}
	var ev anthropic.MessageStreamEventUnion
	if err := json.Unmarshal(data, &ev); err != nil {
		return false, fmt.Errorf("protocol: claude stream event is not valid JSON: %w: %s", err, data[:min(len(data), 512)])
	}
	if s.settled {
		// The reply is whole; only its usage, an error and the stop follow.
		switch ev.Type {
		case "message_start":
			return false, s.startUsage(ev.Message)
		case "content_block_start", "content_block_delta":
			return false, nil
		}
	}
	switch ev.Type {
	case "message_start":
		return false, s.start(ev.Message)
	case "content_block_start":
		s.open(ev.Index, startBlock(ev.ContentBlock))
	case "content_block_delta":
		s.delta(ev.Index, ev.Delta)
	case "message_delta":
		return false, s.messageDelta(ev)
	case "message_stop":
		// A stop before the stop reason is read past: the reply's end is
		// its stop reason, and a clean end of the stream without one is an
		// interruption (pumpEvents).
		return s.settled, nil
	case "error":
		return true, s.streamError(data)
	case "":
		if claudeErrorShape(data) {
			return true, s.streamError(data)
		}
	}
	return false, nil
}

// streamError is the stream's error event, its data whole: the failure
// classes read the error's type and message from it, as they read the
// SDK's error before.
func (s *claudeStream) streamError(data []byte) error {
	if s.reqID != "" {
		return fmt.Errorf("protocol: claude stream error (request-id %s): %s", s.reqID, bytes.TrimSpace(data))
	}
	return fmt.Errorf("protocol: claude stream error: %s", bytes.TrimSpace(data))
}

// claudeErrorShape reports an event without a type that carries an error
// object, as some relays send an error.
func claudeErrorShape(data []byte) bool {
	var v struct {
		Error json.RawMessage `json:"error"`
	}
	return json.Unmarshal(data, &v) == nil && len(v.Error) > 0 && v.Error[0] == '{'
}

// start applies message_start: its usage, the blocks it already holds
// (each whole, at indexes from 0), and a stop reason when it is the whole
// reply.
func (s *claudeStream) start(m anthropic.Message) error {
	if err := s.startUsage(m); err != nil {
		return err
	}
	for i, b := range m.Content {
		s.open(int64(i), messageBlock(b))
	}
	if m.StopReason != "" {
		s.settle(&schema.Message{Role: schema.Assistant}, string(m.StopReason))
	}
	return nil
}

// startUsage sends message_start's usage, when it reports one.
func (s *claudeStream) startUsage(m anthropic.Message) error {
	if m.JSON.Usage.Valid() {
		u, err := claudeUsage(m.Usage.JSON.InputTokens.Raw(), m.Usage.InputTokens,
			m.Usage.JSON.CacheReadInputTokens.Raw(), m.Usage.CacheReadInputTokens,
			m.Usage.JSON.CacheCreationInputTokens.Raw(), m.Usage.CacheCreationInputTokens,
			m.Usage.JSON.OutputTokens.Raw(), m.Usage.OutputTokens,
			m.Usage.OutputTokensDetails.JSON.ThinkingTokens.Raw(), m.Usage.OutputTokensDetails.ThinkingTokens)
		if err != nil {
			return err
		}
		s.emit(&schema.Message{Role: schema.Assistant, ResponseMeta: &schema.ResponseMeta{Usage: u}})
	}
	return nil
}

// messageDelta applies message_delta: its usage, and the first stop
// reason, which settles the reply.
func (s *claudeStream) messageDelta(ev anthropic.MessageStreamEventUnion) error {
	out := &schema.Message{Role: schema.Assistant}
	if ev.JSON.Usage.Valid() {
		u := ev.Usage
		usage, err := claudeUsage(u.JSON.InputTokens.Raw(), u.InputTokens,
			u.JSON.CacheReadInputTokens.Raw(), u.CacheReadInputTokens,
			u.JSON.CacheCreationInputTokens.Raw(), u.CacheCreationInputTokens,
			u.JSON.OutputTokens.Raw(), u.OutputTokens,
			u.OutputTokensDetails.JSON.ThinkingTokens.Raw(), u.OutputTokensDetails.ThinkingTokens)
		if err != nil {
			return err
		}
		out.ResponseMeta = &schema.ResponseMeta{Usage: usage}
	}
	if stop := string(ev.Delta.StopReason); stop != "" && !s.settled {
		s.settle(out, stop)
		return nil
	}
	if out.ResponseMeta != nil {
		s.emit(out)
	}
	return nil
}

// settle sends the reply's finish reason with what its thinking and its
// searches leave, once.
func (s *claudeStream) settle(out *schema.Message, stop string) {
	s.settled = true
	if out.ResponseMeta == nil {
		out.ResponseMeta = &schema.ResponseMeta{}
	}
	out.ResponseMeta.FinishReason = stop
	if key, v := claudeReplay(s.blocks, s.lost, s.thought); key != "" {
		out.Extra = map[string]any{key: v}
	}
	if s.searching {
		if out.Extra == nil {
			out.Extra = map[string]any{}
		}
		out.Extra[claudeSearchKey] = s.search
	}
	s.emit(out)
}

// claudeStartBlock is a block as it starts, from content_block_start or
// from message_start's content.
type claudeStartBlock struct {
	typ, text, thinking, signature, data, id, name string
	input                                          json.RawMessage
	citations                                      bool
	search                                         *claudeSearchResult
}

func startBlock(u anthropic.ContentBlockStartEventContentBlockUnion) claudeStartBlock {
	b := claudeStartBlock{typ: u.Type, text: u.Text, thinking: u.Thinking, signature: u.Signature, data: u.Data,
		id: u.ID, name: u.Name, citations: len(u.Citations) > 0}
	switch u.Type {
	case claudeKindToolUse:
		b.input = u.AsToolUse().Input
	case "web_search_tool_result":
		r := claudeSearchOf(u.AsWebSearchToolResult().Content)
		b.search = &r
	}
	return b
}

func messageBlock(u anthropic.ContentBlockUnion) claudeStartBlock {
	b := claudeStartBlock{typ: u.Type, text: u.Text, thinking: u.Thinking, signature: u.Signature, data: u.Data,
		id: u.ID, name: u.Name, input: u.Input, citations: len(u.Citations) > 0}
	if u.Type == "web_search_tool_result" {
		r := claudeSearchOf(u.Content)
		b.search = &r
	}
	return b
}

// open starts the block at index. A second start at one index replaces
// the first, as before; the reply then lost a block it showed.
func (s *claudeStream) open(index int64, b claudeStartBlock) {
	if _, ok := s.blocks[index]; ok {
		s.lost = true
	}
	st := &claudeBlockState{kind: b.typ, call: -1}
	s.blocks[index] = st
	switch b.typ {
	case claudeKindText:
		s.lost = s.lost || b.citations
		s.text(st, b.text)
	case claudeKindThinking:
		s.thought = true
		s.thinking(st, b.thinking)
		st.sig.WriteString(b.signature)
	case claudeKindRedacted:
		s.thought = true
		st.data = b.data
	case claudeKindToolUse:
		st.call = s.calls
		s.calls++
		s.lost = s.lost || strings.ContainsRune(b.id+b.name, 0)
		idx := st.call
		s.emit(&schema.Message{Role: schema.Assistant, ToolCalls: []schema.ToolCall{{Index: &idx, ID: b.id,
			Function: schema.FunctionCall{Name: b.name}}}})
		if in := string(b.input); in != "null" {
			s.args(st, in)
		}
	case "server_tool_use":
		if s.searching && b.name == "web_search" {
			st.kind = claudeKindServer
			return
		}
		s.ignore(st, b.typ)
	case "web_search_tool_result":
		if s.searching && b.search != nil {
			st.kind = claudeKindServer
			s.search = append(s.search, *b.search)
			return
		}
		s.ignore(st, b.typ)
	default:
		s.ignore(st, b.typ)
	}
}

// ignore skips a block nobody asked for, with all its deltas.
func (s *claudeStream) ignore(st *claudeBlockState, typ string) {
	st.kind, s.lost = claudeKindIgnored, true
	slog.Warn("protocol: claude reply block of an unrequested type is ignored", "type", typ)
}

// delta applies a block's delta. A delta before its block's start opens
// the block it implies, as the old client took it; arguments for no known
// call, or a delta of another block's kind, are skipped.
func (s *claudeStream) delta(index int64, d anthropic.MessageStreamEventUnionDelta) {
	st, ok := s.blocks[index]
	if !ok {
		kind := claudeDeltaKind(d.Type)
		if kind == "" || kind == claudeKindToolUse {
			s.lost = true
			slog.Warn("protocol: claude delta for a block that never started is ignored", "type", d.Type)
			return
		}
		st = &claudeBlockState{kind: kind, call: -1}
		s.blocks[index] = st
		s.thought = s.thought || kind == claudeKindThinking
	}
	if st.kind == claudeKindIgnored || st.kind == claudeKindServer {
		return
	}
	want := claudeDeltaKind(d.Type)
	switch {
	case d.Type == "citations_delta":
		s.lost = true
		return
	case want == "":
		// A delta the reply cannot keep changes what its blocks were.
		s.lost = true
		slog.Warn("protocol: claude delta of an unknown type is ignored", "type", d.Type)
		return
	case want != st.kind:
		s.lost = true
		slog.Warn("protocol: claude delta of another block's kind is ignored", "type", d.Type, "block", st.kind)
		return
	}
	switch d.Type {
	case "text_delta":
		s.text(st, d.Text)
	case "thinking_delta":
		s.thinking(st, d.Thinking)
	case "signature_delta":
		st.sig.WriteString(d.Signature)
	case "input_json_delta":
		s.args(st, d.PartialJSON)
	}
}

// claudeDeltaKind is the kind of block a delta belongs to, "" for one
// that carries nothing the reply keeps.
func claudeDeltaKind(typ string) string {
	switch typ {
	case "text_delta":
		return claudeKindText
	case "thinking_delta", "signature_delta":
		return claudeKindThinking
	case "input_json_delta":
		return claudeKindToolUse
	}
	return ""
}

func (s *claudeStream) text(st *claudeBlockState, t string) {
	if t == "" {
		return
	}
	st.text.WriteString(t)
	s.emit(&schema.Message{Role: schema.Assistant, Content: t})
}

// thinking sends a thinking block's text, a blank line before a block
// that follows earlier thinking.
func (s *claudeStream) thinking(st *claudeBlockState, t string) {
	if t == "" {
		return
	}
	shown := t
	if st.text.Len() == 0 && s.shown {
		shown = "\n\n" + t
	}
	st.text.WriteString(t)
	s.shown = true
	s.emit(&schema.Message{Role: schema.Assistant, ReasoningContent: shown})
}

// args sends a call's arguments. A call without parameters may repeat an
// empty object as its whole arguments, which joined would not parse: one
// before any other piece is dropped (an object inside the arguments is
// kept).
func (s *claudeStream) args(st *claudeBlockState, a string) {
	if a == "" || a == "{}" && !st.sent {
		return
	}
	// History stores arguments with NUL replaced, which would change what
	// a later thinking block was signed after.
	s.lost = s.lost || strings.ContainsRune(a, 0)
	st.sent = true
	idx := st.call
	s.emit(&schema.Message{Role: schema.Assistant, ToolCalls: []schema.ToolCall{{Index: &idx,
		Function: schema.FunctionCall{Arguments: a}}}})
}

// claudeUsage is a usage snapshot from its counts as raw JSON and decoded
// value: input, cache reads, cache writes, output, thinking. The prompt
// counts all three inputs.
func claudeUsage(rawIn string, in int64, rawRead string, read int64, rawWrite string, write int64,
	rawOut string, out int64, rawThink string, think int64) (*schema.TokenUsage, error) {
	var c usageCounts
	i, r, w := c.count(rawIn, in), c.count(rawRead, read), c.count(rawWrite, write)
	o := c.count(rawOut, out)
	prompt := c.sum(i, r, w)
	u := &schema.TokenUsage{
		PromptTokens:            prompt,
		PromptTokenDetails:      schema.PromptTokenDetails{CachedTokens: r, CacheWriteTokens: w},
		CompletionTokens:        o,
		TotalTokens:             c.sum(prompt, o),
		CompletionTokensDetails: schema.CompletionTokensDetails{ReasoningTokens: c.count(rawThink, think)},
	}
	if err := c.err(); err != nil {
		return nil, err
	}
	return u, nil
}
