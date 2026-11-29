package protocol

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/cloudwego/eino/schema"
)

// claudeBlocksKey is where a reply keeps what its thinking needs to go
// back: its blocks in their order, when the plain shape (one signed
// thinking first, its text and calls after) cannot say them, or Lost when
// the reply thought but cannot be sent back unchanged. The API rejects a
// thinking block that was edited, reordered or partly dropped, and takes a
// reply sent without its thinking; it is runtime-only, kept out of client
// copies, and its replay is bound to the origin and endpoint (originModel).
const claudeBlocksKey = "claude_blocks"

type claudeBlocks struct {
	Blocks []claudeBlock `json:"blocks,omitempty"`
	Lost   bool          `json:"lost,omitempty"`
}

// claudeBlock is one block of a reply: thinking with its signature,
// redacted thinking's data, text, or a tool call by its index among the
// reply's calls.
type claudeBlock struct {
	Type      string `json:"type"`
	Text      string `json:"text,omitempty"`
	Signature string `json:"signature,omitempty"`
	Data      string `json:"data,omitempty"`
	Call      *int   `json:"call,omitempty"`
}

// The kinds of block a reply keeps, as the API names them; claudeKindServer
// and claudeKindIgnored are the stream's own, for blocks it reads but does
// not keep.
const (
	claudeKindText     = "text"
	claudeKindThinking = "thinking"
	claudeKindRedacted = "redacted_thinking"
	claudeKindToolUse  = "tool_use"
	claudeKindServer   = "server"
	claudeKindIgnored  = "ignored"
)

// claudeReplay is what a reply keeps for its thinking, from its blocks by
// index: nothing for a reply that did not think (thought); Lost for one
// that cannot go back whole (lost); the signature alone for the plain
// shape; else its blocks, empty text left out (the API takes no empty
// text block).
func claudeReplay(blocks map[int64]*claudeBlockState, lost, thought bool) (string, any) {
	order := slices.SortedFunc(maps.Keys(blocks), cmp.Compare[int64])
	for _, i := range order {
		b := blocks[i]
		switch b.kind {
		case claudeKindThinking:
			thought = true
			lost = lost || b.sig.Len() == 0 || strings.ContainsRune(b.text.String()+b.sig.String(), 0)
		case claudeKindRedacted:
			thought = true
			lost = lost || b.data == "" || strings.ContainsRune(b.data, 0)
		case claudeKindText:
			lost = lost || strings.ContainsRune(b.text.String(), 0)
		}
	}
	switch {
	case !thought:
		return "", nil
	case lost:
		return claudeBlocksKey, claudeBlocks{Lost: true}
	}
	if sig, ok := claudePlain(order, blocks); ok {
		return claudeSignature, sig
	}
	var out claudeBlocks
	for _, i := range order {
		b := blocks[i]
		switch b.kind {
		case claudeKindThinking:
			out.Blocks = append(out.Blocks, claudeBlock{Type: claudeKindThinking, Text: b.text.String(), Signature: b.sig.String()})
		case claudeKindRedacted:
			out.Blocks = append(out.Blocks, claudeBlock{Type: claudeKindRedacted, Data: b.data})
		case claudeKindText:
			if b.text.Len() > 0 {
				out.Blocks = append(out.Blocks, claudeBlock{Type: claudeKindText, Text: b.text.String()})
			}
		case claudeKindToolUse:
			call := b.call
			out.Blocks = append(out.Blocks, claudeBlock{Type: claudeKindToolUse, Call: &call})
		}
	}
	return claudeBlocksKey, out
}

// claudePlain reports the plain shape and its signature: exactly one
// thinking, first, with text and signature; at most one text with any;
// the calls last, in the order of their indexes in the reply. Empty text
// blocks do not count. History sends it from the message's fields as it
// always has, byte for byte.
func claudePlain(order []int64, blocks map[int64]*claudeBlockState) (string, bool) {
	sig, seen, texts, calls := "", 0, 0, 0
	for _, i := range order {
		b := blocks[i]
		if b.kind == claudeKindText && b.text.Len() == 0 {
			continue
		}
		seen++
		switch b.kind {
		case claudeKindThinking:
			if seen != 1 || b.text.Len() == 0 {
				return "", false
			}
			sig = b.sig.String()
		case claudeKindText:
			if texts++; texts > 1 || calls > 0 {
				return "", false
			}
		case claudeKindToolUse:
			if b.call != calls {
				return "", false
			}
			calls++
		default:
			return "", false
		}
	}
	return sig, sig != ""
}

// assistantBlocks is a reply sent back in its own block order, when it
// kept one that still holds: each call by its index from the committed
// calls, whose ids pair with their results. The API binds the signatures
// to the whole sequence, so a skeleton that does not match the reply's
// calls, or holds a block that cannot be sent, is not sent at all
// (claudeLost).
func assistantBlocks(m *schema.Message) ([]anthropic.ContentBlockParamUnion, bool) {
	b, ok := m.Extra[claudeBlocksKey].(claudeBlocks)
	if !ok || !claudeIntact(b, m) {
		return nil, false
	}
	out := make([]anthropic.ContentBlockParamUnion, 0, len(b.Blocks))
	for _, blk := range b.Blocks {
		switch blk.Type {
		case claudeKindThinking:
			out = append(out, anthropic.NewThinkingBlock(blk.Signature, blk.Text))
		case claudeKindRedacted:
			out = append(out, anthropic.NewRedactedThinkingBlock(blk.Data))
		case claudeKindText:
			out = append(out, anthropic.NewTextBlock(blk.Text))
		case claudeKindToolUse:
			out = append(out, claudeCall(m.ToolCalls[*blk.Call]))
		}
	}
	return out, true
}

// claudeIntact reports a skeleton that can go back as it is: it thought,
// every block is one the API takes whole, and its calls are the reply's
// calls, each once.
func claudeIntact(b claudeBlocks, m *schema.Message) bool {
	if b.Lost || len(b.Blocks) == 0 || len(m.AssistantGenMultiContent) > 0 {
		return false
	}
	used := make([]bool, len(m.ToolCalls))
	thought, calls := false, 0
	for _, blk := range b.Blocks {
		switch blk.Type {
		case claudeKindThinking:
			thought = true
			if blk.Signature == "" {
				return false
			}
		case claudeKindRedacted:
			thought = true
			if blk.Data == "" {
				return false
			}
		case claudeKindText:
			if blk.Text == "" {
				return false
			}
		case claudeKindToolUse:
			if blk.Call == nil || *blk.Call < 0 || *blk.Call >= len(used) || used[*blk.Call] {
				return false
			}
			used[*blk.Call] = true
			calls++
		default:
			return false
		}
	}
	return thought && calls == len(m.ToolCalls)
}

// claudeLost reports a reply of this endpoint that thought but cannot send
// its thinking back: marked so when it was written, or with a skeleton
// that no longer holds.
func claudeLost(m *schema.Message) bool {
	b, ok := m.Extra[claudeBlocksKey].(claudeBlocks)
	return ok && !claudeIntact(b, m)
}
