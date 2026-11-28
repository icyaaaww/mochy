package loop

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/msg/wire"
)

// Runtime-only Extras are replayed like the others, so the canonical
// message covers them; extras without any keep their canonical form.
func TestCanonicalExtrasCoverRuntimeValues(t *testing.T) {
	vals := map[string]json.RawMessage{"sig": json.RawMessage(`"s"`)}
	plain := canonicalExtrasOf(wire.Extras{Origin: "o", Values: vals})
	withRuntime := canonicalExtrasOf(wire.Extras{Origin: "o", Values: vals,
		Runtime: map[string]json.RawMessage{"replay": json.RawMessage(`{"a":1}`)}})
	otherRuntime := canonicalExtrasOf(wire.Extras{Origin: "o", Values: vals,
		Runtime: map[string]json.RawMessage{"replay": json.RawMessage(`{"a":2}`)}})
	if reflect.DeepEqual(plain, withRuntime) || reflect.DeepEqual(withRuntime, otherRuntime) {
		t.Fatal("runtime-only values do not reach the canonical extras")
	}
	want := &canonicalExtras{Origin: "o", Values: []canonicalExtraKV{{Key: "sig", Value: json.RawMessage(`"s"`)}}}
	if !reflect.DeepEqual(plain, want) {
		t.Fatalf("canonical extras without runtime values = %#v, want %#v", plain, want)
	}
	if only := canonicalExtrasOf(wire.Extras{Runtime: map[string]json.RawMessage{"replay": json.RawMessage(`1`)}}); only == nil || len(only.Values) != 1 {
		t.Fatalf("runtime-only extras alone = %#v", only)
	}
	if canonicalExtrasOf(wire.Extras{}) != nil {
		t.Fatal("empty extras have a canonical form")
	}
}
