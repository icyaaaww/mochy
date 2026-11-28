package wire

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

// seedStored adds every stored line of the golden file, and the shapes a
// reader of old or damaged history meets, to f's corpus.
func seedStored(f *testing.F) {
	f.Helper()
	golden, err := os.ReadFile("testdata/v1.golden")
	if err != nil {
		f.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(golden)), "\n") {
		_, raw, ok := strings.Cut(line, "\t")
		if !ok {
			f.Fatalf("golden line %q has no tab", line)
		}
		f.Add([]byte(raw))
	}
	for _, s := range []string{
		`{"type":{"kind":"node","v":2},"body":{"id":"n","role":"user"}}`,
		`{"type":{"kind":"node","v":0},"body":{"id":"n","role":"user"}}`,
		`{"type":{"kind":"node","v":-1},"body":{}}`,
		`{"type":{"kind":"nope","v":1},"body":{}}`,
		`{"type":{"kind":"","v":1},"body":{}}`,
		`{"type":{"kind":"node","v":1},"body":null}`,
		`{"type":{"kind":"node","v":1},"body":[]}`,
		`{"type":{"kind":"node","v":1},"body":{"id":"n","role":"user","parts":[{"t":"nope"}]}}`,
		`{"type":{"kind":"node","v":1},"body":{"id":"n","role":"user","parts":[{"t":"text","text":"a\u0000b"}]}}`,
		`{"type":{"kind":"node","v":1}}`,
		`{"type":{"kind":"node","v":1},"body":{"id":"n","role":"user","extras":{"values":{}}}}`,
		`{"type":{"kind":"node","v":1},"body":{"id":"n","role":"assistant","parts":[{"t":"text","text":"a"}],"extras":{"origin":"o","runtime":{}}}}`,
		`{"type":{"kind":"node","v":1},"body":{"id":"n","role":"assistant","parts":[{"t":"text","text":"a"}],"extras":{"origin":"o","values":{"k":"1"},"runtime":{"r":{"x":"a\u0000b"}}}}}`,
		`{}`,
	} {
		f.Add([]byte(s))
	}
}

// checkStored holds a table to what stored history may rely on, for any
// bytes read as a stored line: a kind or version it does not know is
// refused, never read as something else; a refusal is one of the two
// declared errors; what it does read encodes, and copying it again and
// again changes nothing after the first copy. The first copy may normalize
// a form this build never writes (an empty "values" object reads, and is
// written back as no extras at all), so the bytes are compared from the
// second copy on.
func checkStored[T any](t *testing.T, data []byte, table codecTable[T],
	upcast func(RawEntry) (T, error), encode func(T) (RawEntry, error)) {
	t.Helper()
	var raw RawEntry
	if json.Unmarshal(data, &raw) != nil {
		return
	}
	v, err := upcast(raw)
	c, known := table[raw.Type.Kind]
	inRange := known && raw.Type.Version >= 1 && raw.Type.Version <= c.current
	if err != nil {
		if !errors.Is(err, ErrMalformedEntry) && !errors.Is(err, ErrUnknownEntryVersion) {
			t.Fatalf("%s v%d refused with %v, want ErrMalformedEntry or ErrUnknownEntryVersion", raw.Type.Kind, raw.Type.Version, err)
		}
		if !known && !errors.Is(err, ErrMalformedEntry) || known && !inRange && !errors.Is(err, ErrUnknownEntryVersion) {
			t.Fatalf("%s v%d refused with the wrong error: %v", raw.Type.Kind, raw.Type.Version, err)
		}
		return
	}
	if !inRange {
		t.Fatalf("%s v%d was read: a kind or version this build does not know must be refused", raw.Type.Kind, raw.Type.Version)
	}
	copies := make([]RawEntry, 3)
	for i := range copies {
		if copies[i], err = encode(v); err != nil {
			t.Fatalf("copy %d of %s cannot encode: %v", i+1, raw.Type.Kind, err)
		}
		if v, err = upcast(copies[i]); err != nil {
			t.Fatalf("copy %d of %s does not read back: %v\n%s", i+1, raw.Type.Kind, err, copies[i].Body)
		}
	}
	if copies[1].Type != copies[2].Type || !bytes.Equal(copies[1].Body, copies[2].Body) {
		t.Fatalf("%s keeps changing across copies:\n2nd %s\n3rd %s", raw.Type.Kind, copies[1].Body, copies[2].Body)
	}
}

// FuzzUpcastEntry: any bytes read as a stored log entry (the dependency of
// every history read).
func FuzzUpcastEntry(f *testing.F) {
	seedStored(f)
	f.Fuzz(func(t *testing.T, data []byte) { checkStored(t, data, entries, Upcast, Encode) })
}

// FuzzUpcastFact: any bytes read as a stored fact.
func FuzzUpcastFact(f *testing.F) {
	seedStored(f)
	f.Fuzz(func(t *testing.T, data []byte) { checkStored(t, data, facts, UpcastFact, EncodeFact) })
}
