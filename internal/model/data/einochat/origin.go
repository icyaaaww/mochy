package einochat

import (
	"context"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// originKey is the Extra key naming the endpoint that produced a message.
// It must equal msg.OriginKey, which history conversion reads; einochat may
// not import msg (05-layout), so the value is repeated here.
const originKey = "mochy.origin"

// originModel keeps provider Extras with the endpoint that produced them:
// input messages from another origin lose their Extra, outputs record
// origin and lose the Extras that only repeat a field (redundantExtras).
type originModel struct {
	inner  einomodel.ToolCallingChatModel
	origin string
}

func (m *originModel) Generate(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	out, err := m.inner.Generate(ctx, m.strip(input), opts...)
	if err != nil {
		return nil, err
	}
	m.mark(out)
	dropRedundant(out)
	return out, nil
}

// Stream records origin on the first chunk only: concatenating chunks
// joins string Extras, so marking every chunk would repeat the value.
func (m *originModel) Stream(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (
	*schema.StreamReader[*schema.Message], error) {
	in, err := m.inner.Stream(ctx, m.strip(input), opts...)
	if err != nil {
		return nil, err
	}
	first := true
	return schema.StreamReaderWithConvert(in, func(c *schema.Message) (*schema.Message, error) {
		if first && c != nil {
			first = false
			m.mark(c)
		}
		dropRedundant(c)
		return c, nil
	}), nil
}

func (m *originModel) WithTools(tools []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	inner, err := m.inner.WithTools(tools)
	if err != nil {
		return nil, err
	}
	return &originModel{inner: inner, origin: m.origin}, nil
}

func (m *originModel) mark(out *schema.Message) {
	if out.Extra == nil {
		out.Extra = map[string]any{}
	}
	out.Extra[originKey] = m.origin
}

// strip returns input with foreign Extras removed, copying only the
// messages it changes; the caller's slice and messages are not modified.
func (m *originModel) strip(input []*schema.Message) []*schema.Message {
	var out []*schema.Message
	for i, msg := range input {
		if msg == nil || len(msg.Extra) == 0 || msg.Extra[originKey] == m.origin {
			continue
		}
		if out == nil {
			out = append([]*schema.Message(nil), input...)
		}
		c := *msg
		c.Extra = nil
		out[i] = &c
	}
	if out == nil {
		return input
	}
	return out
}

// redundantExtras are Extra keys a client sets beside a message field that
// already carries the same value, or that only a search reads (searchModel,
// inside this wrapper). History keeps the field and no citations, so they
// are dropped here, on every reply; a key history does not know is
// otherwise reported when the reply is written.
var redundantExtras = []string{
	"reasoning-content",                        // eino-ext libs/acl/openai keyOfReasoningContent: Message.ReasoningContent
	"_eino_claude_cache_creation_input_tokens", // eino-ext claude: Usage.PromptTokenDetails.CacheWriteTokens
	"openai-annotations",                       // eino-ext libs/acl/openai keyOfAnnotations: a reply's citations
}

func dropRedundant(m *schema.Message) {
	if m == nil || len(m.Extra) == 0 {
		return
	}
	for _, k := range redundantExtras {
		delete(m.Extra, k)
	}
}
