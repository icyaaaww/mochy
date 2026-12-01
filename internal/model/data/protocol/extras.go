package protocol

import (
	"encoding/json"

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
// blocks, when its thinking needs them to go back (claudeBlocksKey).
func RegisterExtras(r *wire.Registry) error {
	geminiCallListCodec := wire.RuntimeOnly(wire.JSONCodec[[][]byte]())
	geminiCallListCodec.SyncCallIDs = syncGeminiCallSignatures
	for _, e := range []struct {
		key   string
		codec wire.Codec
	}{
		{extraRequestID, wire.JSONCodec[string]()},
		{claudeSignature, wire.JSONCodec[string]()},
		{geminiSignature, wire.JSONCodec[[]byte]()},
		{geminiPartSignatures, wire.JSONCodec[[][]byte]()},
		{geminiCallSignatures, wire.JSONCodec[map[string][]byte]()},
		{geminiCallSigList, geminiCallListCodec},
		{openRouterDetails, wire.JSONCodec[json.RawMessage]()},
		{endpointKey, wire.RuntimeOnly(wire.JSONCodec[string]())},
		{responsesItemsKey, wire.RuntimeOnly(wire.JSONCodec[responsesItems]())},
		{claudeBlocksKey, wire.RuntimeOnly(wire.JSONCodec[claudeBlocks]())},
	} {
		if err := r.Register(e.key, e.codec); err != nil {
			return err
		}
	}
	return nil
}
