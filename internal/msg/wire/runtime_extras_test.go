package wire

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func runtimeRegistry(t *testing.T) *Registry {
	t.Helper()
	r := registry(t)
	if err := r.Register("replay", RuntimeOnly(JSONCodec[sig]())); err != nil {
		t.Fatal(err)
	}
	return r
}

// A runtime-only key is stored apart from the others and decoded with them.
func TestRuntimeOnlyKeysStoredApart(t *testing.T) {
	r := runtimeRegistry(t)
	in := map[string]any{"sig": sig{"s"}, "replay": sig{"r"}}
	x, err := r.Encode("openai:c1", in)
	if err != nil {
		t.Fatal(err)
	}
	want := Extras{Origin: "openai:c1",
		Values:  map[string]json.RawMessage{"sig": json.RawMessage(`{"value":"s"}`)},
		Runtime: map[string]json.RawMessage{"replay": json.RawMessage(`{"value":"r"}`)}}
	if !reflect.DeepEqual(x, want) {
		t.Fatalf("Encode = %#v, want %#v", x, want)
	}
	back, err := r.Decode(x)
	if err != nil || !reflect.DeepEqual(back, in) {
		t.Fatalf("Decode = %#v, %v; want %#v", back, err, in)
	}
	only, err := r.Encode("openai:c1", map[string]any{"replay": sig{"r"}})
	if err != nil || only.Values != nil || len(only.Runtime) != 1 {
		t.Fatalf("runtime-only alone: %#v, %v", only, err)
	}
}

// Client copies keep the ordinary values and lose the runtime-only ones;
// a private origin still loses everything.
func TestPublicDropsRuntimeOnlyValues(t *testing.T) {
	x := Extras{Origin: "openai:c1",
		Values:  map[string]json.RawMessage{"sig": json.RawMessage(`{"value":"s"}`)},
		Runtime: map[string]json.RawMessage{"replay": json.RawMessage(`{"value":"r"}`)}}
	pub := Node{ID: "n1", Extras: x}.Public()
	if pub.Extras.Runtime != nil || !reflect.DeepEqual(pub.Extras.Values, x.Values) || pub.Extras.Origin != x.Origin {
		t.Fatalf("public extras = %#v", pub.Extras)
	}
	x.Origin = PrivateOriginPrefix + "c1"
	if pub := (Node{ID: "n1", Extras: x}).Public(); !reflect.DeepEqual(pub.Extras, Extras{}) {
		t.Fatalf("private origin public extras = %#v", pub.Extras)
	}
}

// NUL escapes are cleaned in the runtime-only section as in the others.
func TestSanitizedCleansRuntimeOnlyValues(t *testing.T) {
	n := Node{ID: "n1", Role: RoleAssistant, Parts: Parts{Text{Text: "a"}},
		Extras: Extras{Runtime: map[string]json.RawMessage{"replay": json.RawMessage(`{"value":"a\u0000b"}`)}}}
	got := Sanitized(n)
	if strings.Contains(string(got.Extras.Runtime["replay"]), `\u0000`) {
		t.Fatalf("runtime value kept a NUL escape: %s", got.Extras.Runtime["replay"])
	}
	if !strings.Contains(string(n.Extras.Runtime["replay"]), `\u0000`) {
		t.Fatal("Sanitized changed its input")
	}
}

// A server that predates the runtime section reads a node that has one:
// the section is ignored, the rest decodes as before.
func TestRuntimeSectionRollbackCompatible(t *testing.T) {
	type legacyExtras struct {
		Origin string                     `json:"origin,omitempty"`
		Values map[string]json.RawMessage `json:"values,omitempty"`
	}
	x := Extras{Origin: "openai:c1",
		Values:  map[string]json.RawMessage{"sig": json.RawMessage(`{"value":"s"}`)},
		Runtime: map[string]json.RawMessage{"replay": json.RawMessage(`{"value":"r"}`)}}
	b, err := json.Marshal(x)
	if err != nil {
		t.Fatal(err)
	}
	var old legacyExtras
	if err := json.Unmarshal(b, &old); err != nil {
		t.Fatalf("legacy decode: %v", err)
	}
	if old.Origin != x.Origin || !reflect.DeepEqual(old.Values, x.Values) {
		t.Fatalf("legacy view = %#v", old)
	}
	plain, err := json.Marshal(Extras{Origin: "o", Values: x.Values})
	if err != nil || strings.Contains(string(plain), "runtime") {
		t.Fatalf("extras without runtime values encode a runtime field: %s", plain)
	}
}
