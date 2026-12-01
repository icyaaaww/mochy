package loop_test

import (
	"context"
	"errors"
	"slices"
	"sync"

	einomodel "github.com/cloudwego/eino/components/model"
	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
)

// turn is one scripted model response. hook runs when the turn is served.
type turn struct {
	text  string
	calls []schema.ToolCall
	stop  string
	err   error
	hook  func()
	// block streams text, then holds the stream open until ctx ends.
	block bool
	// raw, when set, is streamed as is; Generate returns their concat.
	raw []*schema.Message
	// streamErr ends the stream with this error after the chunks.
	streamErr error
	// pace, when set, runs before raw frame i is delivered (a test clock
	// moves there); it runs on the reader's goroutine.
	pace func(i int)
	// salvage, when set, is returned by Bound.TakeSalvage for this turn.
	salvage *modelapp.Salvage
	// routeClear, when set, is returned by Bound.TakeRouteClear for this turn.
	routeClear *modeldomain.RouteState
}

func call(id, name, args string) schema.ToolCall {
	return schema.ToolCall{ID: id, Type: "function", Function: schema.FunctionCall{Name: name, Arguments: args}}
}

var errScriptDone = errors.New("fake model: script exhausted")

// fakeModel is a hand-written eino ToolCallingChatModel serving turns in
// order. It records the messages and bound tool definitions of every request.
type fakeModel struct {
	mu             sync.Mutex
	turns          []turn
	inputs         [][]*schema.Message
	toolSeq        [][]*schema.ToolInfo
	pendingSalvage *modelapp.Salvage
	pendingClear   *modeldomain.RouteState
}

func (m *fakeModel) takeSalvage() *modelapp.Salvage {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.pendingSalvage
	m.pendingSalvage = nil
	return s
}

func (m *fakeModel) takeRouteClear() *modeldomain.RouteState {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.pendingClear
	m.pendingClear = nil
	return r
}

func (m *fakeModel) next(in []*schema.Message, tools []*schema.ToolInfo) (turn, error) {
	m.mu.Lock()
	m.inputs = append(m.inputs, append([]*schema.Message(nil), in...))
	m.toolSeq = append(m.toolSeq, slices.Clone(tools))
	m.pendingSalvage = nil
	m.pendingClear = nil
	if len(m.turns) == 0 {
		m.mu.Unlock()
		return turn{}, errScriptDone
	}
	t := m.turns[0]
	m.turns = m.turns[1:]
	m.pendingSalvage = t.salvage
	m.pendingClear = t.routeClear
	m.mu.Unlock()
	if t.hook != nil {
		t.hook()
	}
	return t, t.err
}

func (m *fakeModel) calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.inputs)
}

func (m *fakeModel) input(i int) []*schema.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.inputs[i]
}

func (m *fakeModel) toolsAt(i int) []*schema.ToolInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.toolSeq[i]
}

func (m *fakeModel) Generate(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	return m.generateWith(ctx, in, toolsFromOpts(nil, opts), opts...)
}

func (m *fakeModel) generateWith(_ context.Context, in []*schema.Message, tools []*schema.ToolInfo, _ ...einomodel.Option) (*schema.Message, error) {
	t, err := m.next(in, tools)
	if err != nil {
		return nil, err
	}
	if t.raw != nil {
		return schema.ConcatMessages(t.raw)
	}
	out := schema.AssistantMessage(t.text, t.calls)
	out.ResponseMeta = &schema.ResponseMeta{FinishReason: t.stop}
	return out, nil
}

// Stream sends the text in two chunks, then one chunk per call, then the
// finish reason.
func (m *fakeModel) Stream(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	return m.streamWith(ctx, in, toolsFromOpts(nil, opts), opts...)
}

func toolsFromOpts(bound []*schema.ToolInfo, opts []einomodel.Option) []*schema.ToolInfo {
	if co := einomodel.GetCommonOptions(nil, opts...); co != nil && len(co.Tools) > 0 {
		return co.Tools
	}
	return bound
}

func (m *fakeModel) streamWith(ctx context.Context, in []*schema.Message, tools []*schema.ToolInfo, _ ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	t, err := m.next(in, tools)
	if err != nil {
		return nil, err
	}
	if t.raw != nil && t.streamErr == nil {
		return paced(schema.StreamReaderFromArray(t.raw), t.pace), nil
	}
	if t.block {
		r, w := schema.Pipe[*schema.Message](1)
		go func() {
			defer w.Close()
			w.Send(schema.AssistantMessage(t.text, nil), nil)
			<-ctx.Done()
			w.Send(nil, ctx.Err())
		}()
		return r, nil
	}
	chunks := slices.Clone(t.raw)
	if t.text != "" {
		h := len(t.text) / 2
		chunks = append(chunks, schema.AssistantMessage(t.text[:h], nil), schema.AssistantMessage(t.text[h:], nil))
	}
	for i, c := range t.calls {
		c.Index = &i
		chunks = append(chunks, schema.AssistantMessage("", []schema.ToolCall{c}))
	}
	if t.streamErr != nil {
		r, w := schema.Pipe[*schema.Message](len(chunks) + 1)
		go func() {
			defer w.Close()
			for _, c := range chunks {
				w.Send(c, nil)
			}
			w.Send(nil, t.streamErr)
		}()
		return paced(r, t.pace), nil
	}
	last := schema.AssistantMessage("", nil)
	last.ResponseMeta = &schema.ResponseMeta{FinishReason: t.stop, Usage: &schema.TokenUsage{PromptTokens: 10}}
	return schema.StreamReaderFromArray(append(chunks, last)), nil
}

// paced runs pace before each frame reaches the reader.
func paced(sr *schema.StreamReader[*schema.Message], pace func(int)) *schema.StreamReader[*schema.Message] {
	if pace == nil {
		return sr
	}
	i := 0
	return schema.StreamReaderWithConvert(sr, func(c *schema.Message) (*schema.Message, error) {
		pace(i)
		i++
		return c, nil
	})
}

func (m *fakeModel) WithTools(tools []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	return &boundFakeModel{fakeModel: m, tools: slices.Clone(tools)}, nil
}

type boundFakeModel struct {
	*fakeModel
	tools []*schema.ToolInfo
}

func (b *boundFakeModel) Generate(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	return b.generateWith(ctx, in, toolsFromOpts(b.tools, opts), opts...)
}

func (b *boundFakeModel) Stream(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	return b.streamWith(ctx, in, toolsFromOpts(b.tools, opts), opts...)
}

func (b *boundFakeModel) WithTools(tools []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	return &boundFakeModel{fakeModel: b.fakeModel, tools: slices.Clone(tools)}, nil
}

// fakeTool is a registered tool; the loop never runs it through eino, only
// through Exec.
type fakeTool struct {
	name   string
	traits tool.Traits
}

func (f fakeTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: f.name, Desc: f.name}, nil
}

func (f fakeTool) InvokableRun(context.Context, string, ...einotool.Option) (string, error) {
	return "", errors.New("fake tool: run through Exec only")
}

func (f fakeTool) Traits() tool.Traits { return f.traits }

var _ toolrt.Tool = fakeTool{}

// modelFailure is a final model error.
type modelFailure struct{ kind runevent.FailureKind }

func (e modelFailure) Error() string                     { return "model failed: " + string(e.kind) }
func (e modelFailure) FailureKind() runevent.FailureKind { return e.kind }
func (e modelFailure) Retryable() bool                   { return false }
