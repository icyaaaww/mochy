package protocol

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/model/app"
)

// originKey is the Extra key naming the endpoint that produced a message.
// It must equal msg.OriginKey, which history conversion reads; protocol may
// not import msg (05-layout), so the value is repeated here.
const originKey = "mochy.origin"

// roleDeveloper is the vendor-neutral role for harness-authored context and
// reminder messages; it must equal msg.RoleDeveloper (protocol may not import
// msg, 05-layout).
const roleDeveloper schema.RoleType = "developer"

// endpointKey is the Extra key holding the endpoint print of the address a
// reply came from (endpointPrint). Origin names the channel and model, not
// the address, so a channel edited in place to another address would
// otherwise send its signatures and encrypted reasoning there.
const endpointKey = "protocol_endpoint"

// endpointPrint fingerprints the address cfg sends to on format f: the full
// endpoint template when one is set, else the base URL. It depends only on
// configuration, so a Stream and a Generate of the same channel agree, and
// it is a digest: history keeps no address.
func endpointPrint(f string, base, endpoint string) string {
	target := base
	if endpoint != "" {
		target = endpoint
	}
	sum := sha256.Sum256([]byte(f + "\n" + target))
	return hex.EncodeToString(sum[:12])
}

// originModel keeps provider Extras with the endpoint that produced them:
// input messages from another origin, or that record another endpoint
// print, lose their Extra; outputs record origin and the endpoint print and
// lose the Extras that only repeat a field (redundantExtras). A message
// without a print (written before prints existed) is judged by origin alone.
type originModel struct {
	inner    einomodel.ToolCallingChatModel
	origin   string
	endpoint string
}

func (m *originModel) Generate(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	out, err := m.inner.Generate(ctx, m.strip(input), opts...)
	if err != nil {
		return nil, err
	}
	m.mark(out)
	m.markSplit(out)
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
		if c != nil {
			m.markSplit(c)
			if first {
				first = false
				m.mark(c)
			}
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
	return &originModel{inner: inner, origin: m.origin, endpoint: m.endpoint}, nil
}

func (m *originModel) mark(out *schema.Message) {
	if out.Extra == nil {
		out.Extra = map[string]any{}
	}
	out.Extra[originKey] = m.origin
	out.Extra[endpointKey] = m.endpoint
}

func (m *originModel) markSplit(out *schema.Message) {
	if out == nil || len(out.Extra) == 0 {
		return
	}
	sp, ok := out.Extra[app.StreamSplitKey].(*app.StreamSplit)
	if !ok || sp == nil {
		return
	}
	if sp.Keep != nil {
		m.mark(sp.Keep)
		dropRedundant(sp.Keep)
	}
	if sp.Remnant != nil {
		if sp.Remnant.Extra == nil {
			sp.Remnant.Extra = map[string]any{}
		}
		sp.Remnant.Extra[originKey] = m.origin
		dropRedundant(sp.Remnant)
	}
}

// strip returns input with foreign Extras removed, copying only the
// messages it changes; the caller's slice and messages are not modified.
// Public message/tool-call skeletons (stripped of upstream IDs, status,
// thinking signatures, and encrypted reasoning) survive cross-origin and
// cross-endpoint switches.
func (m *originModel) strip(input []*schema.Message) []*schema.Message {
	var out []*schema.Message
	for i, msg := range input {
		if msg == nil || len(msg.Extra) == 0 || m.own(msg.Extra) {
			continue
		}
		if out == nil {
			out = append([]*schema.Message(nil), input...)
		}
		c := *msg
		c.Extra = publicExtra(msg.Extra)
		out[i] = &c
	}
	if out == nil {
		return input
	}
	return out
}

func publicExtra(extra map[string]any) map[string]any {
	items, hasItems := publicResponsesItems(extra[responsesItemsKey])
	order, hasOrder := publicInterleavedOrder(extra[claudeBlocksKey])
	if !hasItems && !hasOrder {
		return nil
	}
	out := make(map[string]any, 2)
	if hasItems {
		out[responsesItemsKey] = items
	}
	if hasOrder {
		out[interleavedOrderKey] = order
	}
	return out
}

// own reports whether Extras came from this origin and, when they record
// one, this endpoint.
func (m *originModel) own(extra map[string]any) bool {
	if extra[originKey] != m.origin {
		return false
	}
	print, ok := extra[endpointKey]
	return !ok || print == m.endpoint
}

// redundantExtras are Extra keys a client sets beside a message field that
// already carries the same value, or that only a search reads (searchModel,
// inside this wrapper). History keeps the field and no citations, so they
// are dropped here, on every reply; a key history does not know is
// otherwise reported when the reply is written.
var redundantExtras = []string{
	chatSearchKey,      // the Chat Completions rows: a search reply's annotations
	responsesSearchKey, // the Responses row: what a reply's searches did
	claudeSearchKey,    // the Messages API row: what a reply's searches returned
	geminiSearchKey,    // the Gemini API row: the pages a reply's grounding cites
}

func dropRedundant(m *schema.Message) {
	if m == nil || len(m.Extra) == 0 {
		return
	}
	for _, k := range redundantExtras {
		delete(m.Extra, k)
	}
}
