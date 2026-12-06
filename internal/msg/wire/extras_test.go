package wire

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"
)

type sig struct {
	Value string `json:"value"`
}

func registry(t *testing.T) *Registry {
	t.Helper()
	r := NewRegistry()
	if err := r.Register("sig", JSONCodec[sig]()); err != nil {
		t.Fatal(err)
	}
	if err := r.Register("n", JSONCodec[int]()); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRegistryRoundTrip(t *testing.T) {
	r := registry(t)
	in := map[string]any{"sig": sig{"s"}, "n": 7}
	x, err := r.Encode("anthropic:c1", in)
	if err != nil {
		t.Fatal(err)
	}
	want := Extras{Origin: "anthropic:c1", Values: map[string]json.RawMessage{
		"sig": json.RawMessage(`{"value":"s"}`), "n": json.RawMessage(`7`)}}
	if !reflect.DeepEqual(x, want) {
		t.Fatalf("Encode = %#v, want %#v", x, want)
	}
	back, err := r.Decode(x)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, in) {
		t.Fatalf("Decode = %#v, want %#v", back, in)
	}
	if r.Dropped() != 0 {
		t.Fatalf("Dropped = %d, want 0", r.Dropped())
	}
}

func TestRegistryDropsUnregistered(t *testing.T) {
	r := registry(t)
	var reported []string
	r.OnWriteDrop(func(origin, key string) { reported = append(reported, origin+" "+key) })
	x, err := r.Encode("o", map[string]any{"sig": sig{"s"}, "foreign": 1, "other": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := x.Values["foreign"]; ok || len(x.Values) != 1 {
		t.Fatalf("Encode kept unregistered keys: %v", x.Values)
	}
	if r.Dropped() != 2 {
		t.Fatalf("Dropped after Encode = %d, want 2", r.Dropped())
	}
	stored := Extras{Values: map[string]json.RawMessage{"gone": json.RawMessage(`1`), "n": json.RawMessage(`3`)}}
	got, err := r.Decode(stored)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, map[string]any{"n": 3}) || r.Dropped() != 3 {
		t.Fatalf("Decode = %v dropped %d, want map[n:3] dropped 3", got, r.Dropped())
	}
	// Only the write drops are reported: a read keeps the stored bytes.
	slices.Sort(reported)
	if want := []string{"o foreign", "o other"}; !slices.Equal(reported, want) {
		t.Fatalf("reported %q, want %q", reported, want)
	}
}

func TestRegistryEmpty(t *testing.T) {
	r := registry(t)
	x, err := r.Encode("", nil)
	if err != nil || !reflect.DeepEqual(x, Extras{}) {
		t.Fatalf("Encode(nil) = %#v, %v", x, err)
	}
	m, err := r.Decode(Extras{})
	if err != nil || m != nil {
		t.Fatalf("Decode(empty) = %#v, %v", m, err)
	}
}

func TestRegistryErrors(t *testing.T) {
	r := registry(t)
	if err := r.Register("sig", JSONCodec[sig]()); !errors.Is(err, ErrDuplicateExtra) {
		t.Errorf("duplicate Register err = %v", err)
	}
	if _, err := r.Encode("o", map[string]any{"n": "not an int"}); err == nil {
		t.Error("Encode of a wrongly typed value succeeded")
	}
	if _, err := r.Decode(Extras{Values: map[string]json.RawMessage{"n": json.RawMessage(`"x"`)}}); err == nil {
		t.Error("Decode of a bad body succeeded")
	}
}

// A message whose parts were rewritten keeps its origin and every value
// not bound to those parts; a part-bound value is dropped, or takes the
// value its codec declares for unbound parts, in Values and Runtime alike.
// An unregistered key is not the registry's to judge and stays.
func TestDropPartBound(t *testing.T) {
	r := NewRegistry()
	for key, c := range map[string]Codec{
		"call_sig":   JSONCodec[string](),
		"part_sigs":  PartBoundTo(JSONCodec[[]string](), nil),
		"blocks":     PartBoundTo(RuntimeOnly(JSONCodec[map[string]bool]()), json.RawMessage(`{"lost":true}`)),
		"items":      PartBoundTo(RuntimeOnly(JSONCodec[[]string]()), nil),
		"print":      RuntimeOnly(JSONCodec[string]()),
		"never_used": PartBoundTo(JSONCodec[string](), json.RawMessage(`"x"`)),
	} {
		if err := r.Register(key, c); err != nil {
			t.Fatal(err)
		}
	}
	in := Extras{Origin: "ch-1/m",
		Values: map[string]json.RawMessage{"call_sig": json.RawMessage(`"c"`), "part_sigs": json.RawMessage(`["a","b"]`),
			"unknown": json.RawMessage(`1`)},
		Runtime: map[string]json.RawMessage{"blocks": json.RawMessage(`{"blocks":[]}`), "items": json.RawMessage(`["i"]`),
			"print": json.RawMessage(`"p"`)}}
	got := r.DropPartBound(in)
	want := Extras{Origin: "ch-1/m",
		Values:  map[string]json.RawMessage{"call_sig": json.RawMessage(`"c"`), "unknown": json.RawMessage(`1`)},
		Runtime: map[string]json.RawMessage{"blocks": json.RawMessage(`{"lost":true}`), "print": json.RawMessage(`"p"`)}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("DropPartBound = %#v, want %#v", got, want)
	}
	if len(in.Values) != 3 || len(in.Runtime) != 3 {
		t.Fatalf("input modified: %#v", in)
	}
	if got := r.DropPartBound(Extras{Origin: "o", Values: map[string]json.RawMessage{"part_sigs": json.RawMessage(`[]`)}}); !reflect.DeepEqual(got, Extras{Origin: "o"}) {
		t.Fatalf("only part-bound values = %#v, want the origin alone", got)
	}
	if got := r.DropPartBound(Extras{}); !reflect.DeepEqual(got, Extras{}) {
		t.Fatalf("empty = %#v", got)
	}
}

// HeaderBoundTo is orthogonal to PartBoundTo: DropHeaderBound drops or replaces
// only header-bound keys while leaving part-bound-only keys, origin, and
// unregistered values untouched.
func TestDropHeaderBound(t *testing.T) {
	r := NewRegistry()
	for key, c := range map[string]Codec{
		"sig":       HeaderBoundTo(JSONCodec[string](), nil),
		"blocks":    HeaderBoundTo(PartBoundTo(RuntimeOnly(JSONCodec[map[string]bool]()), json.RawMessage(`{"lost":true}`)), json.RawMessage(`{"lost":true}`)),
		"prefix":    HeaderBoundTo(RuntimeOnly(JSONCodec[string]()), nil),
		"part_only": PartBoundTo(RuntimeOnly(JSONCodec[[]string]()), nil),
		"print":     RuntimeOnly(JSONCodec[string]()),
	} {
		if err := r.Register(key, c); err != nil {
			t.Fatal(err)
		}
	}
	in := Extras{
		Origin:  "ch-1/m",
		Values:  map[string]json.RawMessage{"sig": json.RawMessage(`"s1"`), "unknown": json.RawMessage(`1`)},
		Runtime: map[string]json.RawMessage{"blocks": json.RawMessage(`{"blocks":[]}`), "prefix": json.RawMessage(`"p1"`), "part_only": json.RawMessage(`["i"]`), "print": json.RawMessage(`"ep"`)},
	}
	if !r.HasHeaderBound(in) {
		t.Fatal("HasHeaderBound = false, want true")
	}
	if r.HasHeaderBound(Extras{Origin: "ch-1/m", Runtime: map[string]json.RawMessage{"part_only": json.RawMessage(`["i"]`), "print": json.RawMessage(`"ep"`)}}) {
		t.Fatal("HasHeaderBound = true for non-header-bound keys, want false")
	}
	got := r.DropHeaderBound(in)
	want := Extras{
		Origin:  "ch-1/m",
		Values:  map[string]json.RawMessage{"unknown": json.RawMessage(`1`)},
		Runtime: map[string]json.RawMessage{"blocks": json.RawMessage(`{"lost":true}`), "part_only": json.RawMessage(`["i"]`), "print": json.RawMessage(`"ep"`)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("DropHeaderBound = %#v, want %#v", got, want)
	}
	if len(in.Values) != 2 || len(in.Runtime) != 4 {
		t.Fatalf("input modified: %#v", in)
	}
}
