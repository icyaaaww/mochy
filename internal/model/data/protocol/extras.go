package protocol

import (
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/mochyai/mochy/internal/msg/wire"
)

// extraRequestID is the response id the openai client puts in Extra (eino-ext
// libs/acl/openai keyOfRequestID); the old history kept it.
const extraRequestID = "openai-request-id"

// openRouterDetails is where the openrouter client keeps a reply's
// reasoning_details, which it sends back on the next request so the model
// continues its own reasoning (eino-ext openrouter
// openrouterReasoningDetailsKey).
const openRouterDetails = "openrouter_reasoning_details"

// RegisterExtras registers the codecs of the provider Extra keys history
// keeps (D-int-63): the openai response id; Claude's thinking signature,
// joined whole from its stream pieces (memory-1#55); Gemini's thought
// signatures, of a text reply, of its output parts and of its calls
// (commits-1#2, memory-1#56); OpenRouter's reasoning details; the
// endpoint print every reply carries (originModel); a Responses reply's
// output items, for its replay (responsesItemsKey); and a Claude reply's
// blocks, when its thinking needs them to go back (claudeBlocksKey).
func RegisterExtras(r *wire.Registry) error {
	for _, e := range []struct {
		key   string
		codec wire.Codec
	}{
		{extraRequestID, stringCodec()},
		{claudeSignature, stringCodec()},
		{geminiSignature, wire.JSONCodec[[]byte]()},
		{geminiPartSignatures, wire.JSONCodec[[][]byte]()},
		{geminiCallSignatures, wire.JSONCodec[map[string][]byte]()},
		{openRouterDetails, opaqueCodec()},
		{endpointKey, wire.RuntimeOnly(stringCodec())},
		{responsesItemsKey, wire.RuntimeOnly(wire.JSONCodec[responsesItems]())},
		{claudeBlocksKey, wire.RuntimeOnly(wire.JSONCodec[claudeBlocks]())},
	} {
		if err := r.Register(e.key, e.codec); err != nil {
			return err
		}
	}
	return nil
}

// stringCodec stores a value of any string kind, as the openai client's
// unexported named string type, and restores it as a string.
func stringCodec() wire.Codec {
	return wire.Codec{
		Encode: func(v any) (json.RawMessage, error) {
			rv := reflect.ValueOf(v)
			if rv.Kind() != reflect.String {
				return nil, fmt.Errorf("protocol: extra value is %T, want a string", v)
			}
			return json.Marshal(rv.String())
		},
		Decode: func(b json.RawMessage) (any, error) {
			var s string
			err := json.Unmarshal(b, &s)
			return s, err
		},
	}
}

// opaqueCodec stores a value of a type the client keeps unexported as its
// JSON, and restores it as the JSON's generic shape ([]any of maps), the
// shape the client reads after a JSON round trip.
func opaqueCodec() wire.Codec {
	return wire.Codec{
		Encode: func(v any) (json.RawMessage, error) { return json.Marshal(v) },
		Decode: func(b json.RawMessage) (any, error) {
			var v any
			err := json.Unmarshal(b, &v)
			return v, err
		},
	}
}
