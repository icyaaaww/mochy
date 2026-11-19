package wire

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// note is a test kind at version 3: v1 stored {"txt"}, v2 renamed it to
// {"text"}, v3 added {"lang"} defaulting to "en".
type note struct {
	Text string `json:"text"`
	Lang string `json:"lang"`
}

func (note) Type() EntryType { return EntryType{"note", 3} }

func rewrite(f func(map[string]any)) Upcaster {
	return func(b json.RawMessage) (json.RawMessage, error) {
		m := map[string]any{}
		if err := json.Unmarshal(b, &m); err != nil {
			return nil, err
		}
		f(m)
		return json.Marshal(m)
	}
}

var noteTable = codecTable[Entry]{"note": {
	current: 3,
	ups: []Upcaster{
		rewrite(func(m map[string]any) { m["text"] = m["txt"]; delete(m, "txt") }),
		rewrite(func(m map[string]any) { m["lang"] = "en" }),
	},
	decode: decodeAs[note](entryAs[note]),
}}

func TestUpcastChain(t *testing.T) {
	cases := []struct {
		name string
		raw  RawEntry
		want Entry
		err  error
	}{
		{"v1 lifts twice", RawEntry{EntryType{"note", 1}, json.RawMessage(`{"txt":"a"}`)}, note{"a", "en"}, nil},
		{"v2 lifts once", RawEntry{EntryType{"note", 2}, json.RawMessage(`{"text":"b"}`)}, note{"b", "en"}, nil},
		{"current as is", RawEntry{EntryType{"note", 3}, json.RawMessage(`{"text":"c","lang":"fr"}`)}, note{"c", "fr"}, nil},
		{"newer version", RawEntry{EntryType{"note", 4}, json.RawMessage(`{}`)}, nil, ErrUnknownEntryVersion},
		{"version zero", RawEntry{EntryType{"note", 0}, json.RawMessage(`{}`)}, nil, ErrUnknownEntryVersion},
		{"unknown kind", RawEntry{EntryType{"memo", 1}, json.RawMessage(`{}`)}, nil, ErrMalformedEntry},
		{"upcaster fails", RawEntry{EntryType{"note", 1}, json.RawMessage(`[1]`)}, nil, ErrMalformedEntry},
		{"body does not decode", RawEntry{EntryType{"note", 3}, json.RawMessage(`{"text":1}`)}, nil, ErrMalformedEntry},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := noteTable.upcast(c.raw)
			if !errors.Is(err, c.err) {
				t.Fatalf("err = %v, want %v", err, c.err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %#v, want %#v", got, c.want)
			}
		})
	}
}

func TestUpcastMissingUpcaster(t *testing.T) {
	tab := codecTable[Entry]{"note": {current: 3, ups: []Upcaster{noteTable["note"].ups[0]},
		decode: noteTable["note"].decode}}
	_, err := tab.upcast(RawEntry{EntryType{"note", 1}, json.RawMessage(`{"txt":"a"}`)})
	if !errors.Is(err, ErrUnknownEntryVersion) || !strings.Contains(err.Error(), "v2") {
		t.Fatalf("err = %v, want ErrUnknownEntryVersion naming v2", err)
	}
}

// TestCurrentVersions keeps each type's Type() in step with the version the
// table writes it as. A kind may accept newer versions than it writes, so
// the read current is not the write version.
func TestCurrentVersions(t *testing.T) {
	write := func(c kindCodec[Entry]) int {
		if c.write != 0 {
			return c.write
		}
		return c.current
	}
	for _, c := range goldenEntries {
		if got, want := c.e.Type().Version, write(entries[c.e.Type().Kind]); got != want {
			t.Errorf("%s: Type v%d, table writes v%d", c.name, got, want)
		}
	}
	for _, c := range goldenFacts {
		if got, want := c.f.Type().Version, facts[c.f.Type().Kind].current; got != want {
			t.Errorf("%s: Type v%d, table v%d", c.name, got, want)
		}
	}
	if len(entries) != 5 || len(facts) != 7 {
		t.Errorf("tables have %d entry and %d fact kinds; cover new kinds in the golden test", len(entries), len(facts))
	}
}

func TestUpcastRejectsUnknownPart(t *testing.T) {
	raw := RawEntry{Node{}.Type(), json.RawMessage(`{"id":"n","role":"user","parts":[{"t":"audio"}]}`)}
	if _, err := Upcast(raw); !errors.Is(err, ErrMalformedEntry) {
		t.Fatalf("err = %v, want ErrMalformedEntry", err)
	}
}

func TestEncodeUnknownKind(t *testing.T) {
	if _, err := Encode(note{}); err == nil {
		t.Fatal("Encode of an unregistered kind succeeded")
	}
}

// TestUpcastV1WithoutTurnMeta: entries stored before Incomplete, ClientID,
// Usage, Display and the Failure details existed read back with them zero.
func TestUpcastV1WithoutTurnMeta(t *testing.T) {
	cases := []struct {
		name string
		raw  RawEntry
		want Entry
	}{
		{"node", RawEntry{EntryType{KindNode, 1}, json.RawMessage(`{"id":"n1","role":"assistant","parts":[{"t":"text","text":"ok"}]}`)},
			Node{ID: "n1", Role: RoleAssistant, Parts: Parts{Text{"ok"}}}},
		{"failure", RawEntry{EntryType{KindFailure, 1}, json.RawMessage(`{"run":"r1","on_node":"n2","kind":"internal"}`)},
			Failure{Run: "r1", OnNode: "n2", Kind: "internal"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Upcast(c.raw)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %#v, want %#v", got, c.want)
			}
		})
	}
}

// TestNextVersionRefused: what the next release could write, a newer
// version of any kind, a new kind or a new part, is refused by this one
// with an error naming it, never read as something else.
func TestNextVersionRefused(t *testing.T) {
	next := func(kind string, current int) RawEntry {
		return RawEntry{EntryType{kind, current + 1}, json.RawMessage(`{}`)}
	}
	for kind, c := range entries {
		_, err := Upcast(next(kind, c.current))
		if want := fmt.Sprintf("%s v%d", kind, c.current+1); !errors.Is(err, ErrUnknownEntryVersion) || !strings.Contains(err.Error(), want) {
			t.Errorf("entry %s: err = %v, want ErrUnknownEntryVersion naming %q", kind, err, want)
		}
	}
	for kind, c := range facts {
		_, err := UpcastFact(next(kind, c.current))
		if want := fmt.Sprintf("%s v%d", kind, c.current+1); !errors.Is(err, ErrUnknownEntryVersion) || !strings.Contains(err.Error(), want) {
			t.Errorf("fact %s: err = %v, want ErrUnknownEntryVersion naming %q", kind, err, want)
		}
	}
	refused := []struct {
		raw  RawEntry
		name string
	}{
		{RawEntry{EntryType{"bookmark", 1}, json.RawMessage(`{}`)}, `"bookmark"`},
		{RawEntry{Node{}.Type(), json.RawMessage(`{"id":"n","role":"user","parts":[{"t":"audio"}]}`)}, `"audio"`},
	}
	for _, c := range refused {
		if _, err := Upcast(c.raw); !errors.Is(err, ErrMalformedEntry) || !strings.Contains(err.Error(), c.name) {
			t.Errorf("err = %v, want ErrMalformedEntry naming %s", err, c.name)
		}
	}
}
