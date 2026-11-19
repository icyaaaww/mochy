package app

import (
	"bytes"
	"errors"
	"testing"
)

func FuzzDelegationIntent(f *testing.F) {
	for _, seed := range []string{`{"task":"work","title":"task"}`, `{"task":"继续","session":"b1"}`, `{"task":"x","title":"y","fork":true}`, `{}`, `not json`} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		in, err := DecodeIntent(raw)
		if err != nil {
			if !errors.Is(err, ErrBadIntent) {
				t.Fatalf("decode error %v does not identify a bad intent", err)
			}
			return
		}
		encoded, err := EncodeIntent(in)
		if err != nil {
			return // A decoded task may exceed the encoded payload limit.
		}
		if len(encoded) > maxIntentBytes {
			t.Fatalf("encoded %d bytes, limit %d", len(encoded), maxIntentBytes)
		}
		back, err := DecodeIntent(encoded)
		if err != nil {
			t.Fatalf("decode encoded intent: %v", err)
		}
		if back.Task != in.Task || back.Title != in.Title || back.Fork != in.Fork || back.Session != in.Session ||
			back.Background != in.Background || back.Call != in.Call || (back.Agent == nil) != (in.Agent == nil) {
			t.Fatalf("the round trip changed the intent: %+v -> %+v", in, back)
		}
		again, err := EncodeIntent(back)
		if err != nil || !bytes.Equal(encoded, again) {
			t.Fatalf("unstable round trip: %q -> %q, %v", encoded, again, err)
		}
	})
}
