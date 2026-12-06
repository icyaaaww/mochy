package protocol

import (
	"encoding/json"

	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// extraRequestID is the response id a Chat Completions reply keeps in
// Extra, under the key the old history kept it.
const extraRequestID = "openai-request-id"

// openRouterDetails is where an OpenRouter reply keeps its
// reasoning_details, the JSON array the upstream sent, which goes back on
// the next request so the model continues its own reasoning. The old
// history kept it under this key as a JSON array of objects too, each with
// only the fields the old client knew.
const openRouterDetails = "openrouter_reasoning_details"

// RegisterExtras registers the codecs of the provider Extra keys history
// keeps, so they go back to the upstream that made them: the openai
// response id; Claude's thinking signature, joined whole from its stream
// pieces; Gemini's thought signatures, of a text reply, of its output parts
// and of its calls; OpenRouter's reasoning details; the
// endpoint print every reply carries (originModel); a Responses reply's
// output items, for its replay (responsesItemsKey); and a Claude reply's
// blocks, when its thinking needs them to go back (claudeBlocksKey); and
// what a reply's generated images were (app.ImageReplyExtra).
//
// Three of them are bound to the reply's parts (wire.Codec.PartBound), so
// a reply whose parts history rewrote does not send them back: Gemini's
// part signatures, matched to the parts by place; a Responses reply's
// items and a Claude reply's blocks, which carry its text and would send
// it back unrewritten. A Claude reply whose blocks no longer hold is lost
// (claudeBlocks.Lost), so neither it nor an earlier reply sends thinking
// and the thinking kept leaves no gap; the call signatures and the plain
// thinking signature go with the calls and the thinking, which stay.
func RegisterExtras(r *wire.Registry) error {
	geminiCallListCodec := wire.RuntimeOnly(wire.JSONCodec[[][]byte]())
	geminiCallListCodec.SyncCallIDs = syncGeminiCallSignatures
	claudeLost, err := json.Marshal(claudeBlocks{Lost: true})
	if err != nil {
		return err
	}
	for _, e := range []struct {
		key   string
		codec wire.Codec
	}{
		{extraRequestID, wire.JSONCodec[string]()},
		{claudeSignature, wire.HeaderBoundTo(wire.JSONCodec[string](), nil)},
		{geminiSignature, wire.JSONCodec[[]byte]()},
		{geminiPartSignatures, wire.PartBoundTo(wire.JSONCodec[[][]byte](), nil)},
		{geminiCallSignatures, wire.JSONCodec[map[string][]byte]()},
		{geminiCallSigList, geminiCallListCodec},
		{openRouterDetails, wire.JSONCodec[json.RawMessage]()},
		{endpointKey, wire.RuntimeOnly(wire.JSONCodec[string]())},
		{responsesItemsKey, wire.PartBoundTo(wire.RuntimeOnly(wire.JSONCodec[responsesItems]()), nil)},
		{claudeBlocksKey, wire.HeaderBoundTo(wire.PartBoundTo(wire.RuntimeOnly(wire.JSONCodec[claudeBlocks]()), claudeLost), claudeLost)},
		{claudePrefixKey, wire.HeaderBoundTo(wire.RuntimeOnly(wire.JSONCodec[string]()), nil)},
		{app.ImageReplyExtra, wire.JSONCodec[app.ImageReplyMeta]()},
	} {
		if err := r.Register(e.key, e.codec); err != nil {
			return err
		}
	}
	return nil
}
