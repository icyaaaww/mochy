package norm

import "testing"

// info is an environment's tool output as the old server writes it, with
// the given text where Meta's members go.
func info(meta string) string {
	return `{"environment_id":"env","info":{"ID":"env","Kind":"user_machine","Meta":{` + meta + `}}}`
}

func valueOf(t *testing.T, s string) string {
	t.Helper()
	got, ok := New().Value(s).(string)
	if !ok {
		t.Fatalf("Value(%q) is not a string", s)
	}
	return got
}

// A map is written in iteration order by the old server's JSON encoder, so
// Meta's members read in any order from run to run; the order is no
// behaviour and compares equal.
func TestMetaMemberOrderDoesNotMatter(t *testing.T) {
	sorted := info(`"arch":"arm64","hostname":"h","name":"difftest","os":"linux","shell":"/bin/sh"`)
	for _, order := range []string{
		`"os":"linux","arch":"arm64","hostname":"h","shell":"/bin/sh","name":"difftest"`,
		`"hostname":"h","shell":"/bin/sh","name":"difftest","os":"linux","arch":"arm64"`,
		`"shell":"/bin/sh","name":"difftest","os":"linux","arch":"arm64","hostname":"h"`,
	} {
		if got, want := valueOf(t, info(order)), valueOf(t, sorted); got != want {
			t.Errorf("order %s\n got  %s\n want %s", order, got, want)
		}
	}
}

func TestMetaValuesStillCompare(t *testing.T) {
	a := valueOf(t, info(`"name":"difftest","shell":"/bin/sh"`))
	for name, other := range map[string]string{
		"value":   info(`"name":"difftest","shell":"/bin/bash"`),
		"key":     info(`"name":"difftest","shel":"/bin/sh"`),
		"missing": info(`"name":"difftest"`),
		"extra":   info(`"name":"difftest","shell":"/bin/sh","os":"linux"`),
	} {
		if valueOf(t, other) == a {
			t.Errorf("a different Meta (%s) compares equal", name)
		}
	}
}

// Struct fields are written in declaration order, which is deterministic
// and read by the model: only Meta is a map.
func TestOtherObjectsKeepTheirOrder(t *testing.T) {
	a := valueOf(t, `{"ID":"env","Kind":"container"}`)
	b := valueOf(t, `{"Kind":"container","ID":"env"}`)
	if a == b {
		t.Fatal("objects with their members in another order compare equal")
	}
	// The same holds beside a Meta.
	if valueOf(t, `{"Kind":"container","Meta":{"b":"1","a":"2"},"ID":"env"}`) ==
		valueOf(t, `{"ID":"env","Meta":{"a":"2","b":"1"},"Kind":"container"}`) {
		t.Fatal("moving members around a Meta compares equal")
	}
}

// A value holding quotes, commas, braces or a member's own text is not
// taken for member boundaries.
func TestMetaValuesWithPunctuation(t *testing.T) {
	a := info(`"name":"a\",\"b\":\"c","os":"x}y"`)
	b := info(`"os":"x}y","name":"a\",\"b\":\"c"`)
	if valueOf(t, a) != valueOf(t, b) {
		t.Errorf("reordering members with punctuation in their values differs\n %s\n %s", valueOf(t, a), valueOf(t, b))
	}
	if got := sortMeta(a); got != info(`"name":"a\",\"b\":\"c","os":"x}y"`) {
		t.Errorf("an already sorted Meta changed: %s", got)
	}
}

func TestEveryMetaInATextIsSorted(t *testing.T) {
	in := `first {"Meta":{"b":"1","a":"2"}} then {"Meta":{"z":"1","y":"2"}}`
	want := `first {"Meta":{"a":"2","b":"1"}} then {"Meta":{"y":"2","z":"1"}}`
	if got := sortMeta(in); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// A Meta that is not an object of strings is left as it is.
func TestMetaOfOtherShapesIsUntouched(t *testing.T) {
	for _, s := range []string{`{"Meta":null}`, `{"Meta":{}}`, `{"Meta":{"b":1,"a":2}}`, `{"Meta":{"b":{"x":"1"},"a":"2"}}`, `no meta here`} {
		if got := sortMeta(s); got != s {
			t.Errorf("sortMeta(%q) = %q", s, got)
		}
	}
}
