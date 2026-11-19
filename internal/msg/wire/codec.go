package wire

import (
	"encoding/json"
	"fmt"
)

// EntryType is the stored kind and version of an entry or fact.
type EntryType struct {
	Kind    string `json:"kind"`
	Version int    `json:"v"`
}

// RawEntry is a stored entry or fact before upcasting: its type and the
// JSON body written by that version.
type RawEntry struct {
	Type EntryType       `json:"type"`
	Body json.RawMessage `json:"body"`
}

// Upcaster rewrites the body of version v into the body of version v+1.
type Upcaster func(body json.RawMessage) (json.RawMessage, error)

// kindCodec is everything stored about one kind: its current version, the
// upcasters from version 1 (ups[i] lifts version i+1), the version new
// entries are written as (0: current), and the decoder of the current body.
type kindCodec[T any] struct {
	current int
	write   int
	ups     []Upcaster
	decode  func(json.RawMessage) (T, error)
}

type codecTable[T any] map[string]kindCodec[T]

func decodeAs[V any, T any](wrap func(V) T) func(json.RawMessage) (T, error) {
	return func(b json.RawMessage) (T, error) {
		var v V
		if err := json.Unmarshal(b, &v); err != nil {
			var zero T
			return zero, err
		}
		return wrap(v), nil
	}
}

func identityUpcaster(body json.RawMessage) (json.RawMessage, error) {
	return body, nil
}

// upcast lifts raw to the current version of its kind and decodes it.
func (t codecTable[T]) upcast(raw RawEntry) (T, error) {
	var zero T
	c, ok := t[raw.Type.Kind]
	if !ok {
		return zero, fmt.Errorf("%w: kind %q", ErrMalformedEntry, raw.Type.Kind)
	}
	if raw.Type.Version < 1 || raw.Type.Version > c.current {
		return zero, fmt.Errorf("%w: %s v%d (known up to v%d)",
			ErrUnknownEntryVersion, raw.Type.Kind, raw.Type.Version, c.current)
	}
	body := raw.Body
	for v := raw.Type.Version; v < c.current; v++ {
		if v-1 >= len(c.ups) || c.ups[v-1] == nil {
			return zero, fmt.Errorf("%w: no upcaster for %s v%d", ErrUnknownEntryVersion, raw.Type.Kind, v)
		}
		next, err := c.ups[v-1](body)
		if err != nil {
			return zero, fmt.Errorf("%w: upcast %s v%d: %v", ErrMalformedEntry, raw.Type.Kind, v, err)
		}
		body = next
	}
	out, err := c.decode(body)
	if err != nil {
		return zero, fmt.Errorf("%w: %s v%d: %v", ErrMalformedEntry, raw.Type.Kind, raw.Type.Version, err)
	}
	return out, nil
}

// encode stores v as the kind's write version: the previous release may
// still have to read it after a rollback, so a reader accepts more than a
// writer emits.
func (t codecTable[T]) encode(kind string, v any) (RawEntry, error) {
	c, ok := t[kind]
	if !ok {
		return RawEntry{}, fmt.Errorf("wire: no codec for kind %q", kind)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return RawEntry{}, fmt.Errorf("wire: encode %s: %w", kind, err)
	}
	ver := c.current
	if c.write != 0 {
		ver = c.write
	}
	return RawEntry{Type: EntryType{Kind: kind, Version: ver}, Body: b}, nil
}
