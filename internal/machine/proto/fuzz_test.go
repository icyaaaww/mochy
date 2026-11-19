package proto

import (
	"errors"
	"testing"
)

func FuzzUnmarshal(f *testing.F) {
	for _, seed := range []string{`{"v":{"major":1},"t":"ack","ack":{"id":"call","seq":1}}`, `{"v":{"major":1},"t":"hello","hello":{"machine_id":"machine","version":{"major":1}}}`, `null`, `{"t":"chunk"}`, ""} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := Unmarshal(b)
		if err != nil {
			if !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrVersion) {
				t.Fatalf("untyped decode error: %v", err)
			}
			return
		}
		encoded, err := Marshal(m)
		if err != nil {
			t.Fatalf("decoded frame cannot encode: %v", err)
		}
		if _, err := Unmarshal(encoded); err != nil {
			t.Fatalf("encoded frame cannot decode: %v", err)
		}
	})
}
