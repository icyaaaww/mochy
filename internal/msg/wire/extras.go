package wire

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
)

// PrivateOriginPrefix marks provider state that only the model runtime may replay.
const PrivateOriginPrefix = "private:"

// Public removes private provider data from the client copy of a message:
// all of it for a private origin, and the runtime-only values otherwise.
func (n Node) Public() Node {
	if strings.HasPrefix(n.Extras.Origin, PrivateOriginPrefix) {
		n.Extras = Extras{}
	}
	n.Extras.Runtime = nil
	return n
}

// Extras are provider-specific values a model returned with a message,
// stored by key as the codec registered for that key encoded them. Origin
// names the model endpoint that produced them; they are only sent back to
// the same origin. Domains keep Extras without reading them.
//
// Runtime holds the values of keys registered runtime-only (Codec.Runtime):
// replay state no client reads, kept apart so client copies leave it out.
// A server that predates the field ignores it on read.
type Extras struct {
	Origin  string                     `json:"origin,omitempty"`
	Values  map[string]json.RawMessage `json:"values,omitempty"`
	Runtime map[string]json.RawMessage `json:"runtime,omitempty"`
}

// Codec stores one Extra key. Encode turns the in-memory value into JSON;
// Decode turns it back into the value the provider adapter expects.
// Runtime marks a key only the model runtime replays: it is stored in
// Extras.Runtime and left out of client copies (Node.Public).
//
// PartBound marks a value bound to the message's parts as the model
// returned them, by their places or their content: once a read-time
// projection rewrites those parts, the value no longer describes them
// (Registry.DropPartBound). Unbound is the encoded value such a key takes
// then; nil drops it.
//
// HeaderBound marks a value bound to the request header (system, tools, or
// opening snapshot) in effect when the message was produced: once a later
// epoch or header-changing delta supersedes that header, the value no longer
// matches (Registry.DropHeaderBound). HeaderUnbound is the encoded value such
// a key takes then; nil drops it.
type Codec struct {
	Encode        func(v any) (json.RawMessage, error)
	Decode        func(b json.RawMessage) (any, error)
	Runtime       bool
	PartBound     bool
	Unbound       json.RawMessage
	HeaderBound   bool
	HeaderUnbound json.RawMessage
	// SyncCallIDs, when set, runs before encoding an assistant message's Extras
	// with the message's final committed tool call IDs so companion maps stay
	// aligned after call ID normalization.
	SyncCallIDs func(v any, callIDs []string, values map[string]any)
}

// RuntimeOnly returns c marked runtime-only.
func RuntimeOnly(c Codec) Codec {
	c.Runtime = true
	return c
}

// PartBoundTo returns c marked part-bound, taking unbound (nil: none) once
// the parts it was bound to are rewritten.
func PartBoundTo(c Codec, unbound json.RawMessage) Codec {
	c.PartBound, c.Unbound = true, unbound
	return c
}

// HeaderBoundTo returns c marked header-bound, taking unbound (nil: none) once
// a later epoch or header-changing delta supersedes the header it was bound to.
func HeaderBoundTo(c Codec, unbound json.RawMessage) Codec {
	c.HeaderBound, c.HeaderUnbound = true, unbound
	return c
}

// JSONCodec stores values of type T with encoding/json.
func JSONCodec[T any]() Codec {
	return Codec{
		Encode: func(v any) (json.RawMessage, error) {
			t, ok := v.(T)
			if !ok {
				return nil, fmt.Errorf("wire: extra value is %T, want %T", v, *new(T))
			}
			return json.Marshal(t)
		},
		Decode: func(b json.RawMessage) (any, error) {
			var t T
			err := json.Unmarshal(b, &t)
			return t, err
		},
	}
}

var ErrDuplicateExtra = errors.New("wire: extra key already registered")

// Registry is the one table of Extra codecs, filled at startup by the model
// adapters and shared by everything that converts history. Keys nobody
// registered are dropped and counted, never stored blind; a key dropped on
// write is lost for good, so it also goes to the OnWriteDrop hook. Safe for
// concurrent use.
type Registry struct {
	mu        sync.RWMutex
	codecs    map[string]Codec
	writeDrop func(origin, key string)
	dropped   atomic.Int64
}

func NewRegistry() *Registry { return &Registry{codecs: map[string]Codec{}} }

func (r *Registry) Register(key string, c Codec) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.codecs[key]; ok {
		return fmt.Errorf("%w: %q", ErrDuplicateExtra, key)
	}
	r.codecs[key] = c
	return nil
}

// OnWriteDrop sets f to receive each key dropped on write, with the origin
// of the message it came with. host/wire sets it to a warning log.
func (r *Registry) OnWriteDrop(f func(origin, key string)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.writeDrop = f
}

// Dropped is how many unregistered keys were discarded so far.
func (r *Registry) Dropped() int64 { return r.dropped.Load() }

// DropWritten counts key, of a message from origin, discarded on write
// because no codec covers it, and reports it to the OnWriteDrop hook.
func (r *Registry) DropWritten(origin, key string) {
	r.dropped.Add(1)
	r.mu.RLock()
	f := r.writeDrop
	r.mu.RUnlock()
	if f != nil {
		f(origin, key)
	}
}

func (r *Registry) codec(key string) (Codec, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.codecs[key]
	return c, ok
}

// Encode stores the registered keys of values; the others are dropped.
func (r *Registry) Encode(origin string, values map[string]any) (Extras, error) {
	return r.EncodeWithCalls(origin, values, nil)
}

// EncodeWithCalls is Encode that first invokes any registered SyncCallIDs
// hooks with callIDs on a shallow copy of values.
func (r *Registry) EncodeWithCalls(origin string, values map[string]any, callIDs []string) (Extras, error) {
	if len(callIDs) > 0 && len(values) > 0 {
		var synced map[string]any
		for k, v := range values {
			c, ok := r.codec(k)
			if !ok || c.SyncCallIDs == nil {
				continue
			}
			if synced == nil {
				synced = make(map[string]any, len(values)+1)
				for ek, ev := range values {
					synced[ek] = ev
				}
			}
			c.SyncCallIDs(v, callIDs, synced)
		}
		if synced != nil {
			values = synced
		}
	}
	x := Extras{Origin: origin}
	for k, v := range values {
		c, ok := r.codec(k)
		if !ok {
			r.DropWritten(origin, k)
			continue
		}
		b, err := c.Encode(v)
		if err != nil {
			return Extras{}, fmt.Errorf("wire: encode extra %q: %w", k, err)
		}
		dst := &x.Values
		if c.Runtime {
			dst = &x.Runtime
		}
		if *dst == nil {
			*dst = map[string]json.RawMessage{}
		}
		(*dst)[k] = b
	}
	return x, nil
}

// Decode restores the values of x whose key is registered; a key that is no
// longer registered is dropped and counted, its bytes still stored.
func (r *Registry) Decode(x Extras) (map[string]any, error) {
	var out map[string]any
	for _, values := range []map[string]json.RawMessage{x.Values, x.Runtime} {
		for k, b := range values {
			c, ok := r.codec(k)
			if !ok {
				r.dropped.Add(1)
				continue
			}
			v, err := c.Decode(b)
			if err != nil {
				return nil, fmt.Errorf("wire: decode extra %q: %w", k, err)
			}
			if out == nil {
				out = map[string]any{}
			}
			out[k] = v
		}
	}
	return out, nil
}

// DropPartBound is e for a message whose parts a projection rewrote: each
// part-bound value (Codec.PartBound) is dropped, or replaced by its Unbound
// value; Origin and every other value, registered or not, stay as they
// are. e itself is not modified.
func (r *Registry) DropPartBound(e Extras) Extras {
	return Extras{Origin: e.Origin, Values: r.unbind(e.Values, false), Runtime: r.unbind(e.Runtime, false)}
}

// HasHeaderBound reports whether e holds any key registered as HeaderBound.
func (r *Registry) HasHeaderBound(e Extras) bool {
	for _, values := range []map[string]json.RawMessage{e.Values, e.Runtime} {
		for k := range values {
			if c, ok := r.codec(k); ok && c.HeaderBound {
				return true
			}
		}
	}
	return false
}

// DropHeaderBound is e for a message produced before a header-changing epoch
// or delta: each header-bound value (Codec.HeaderBound) is dropped, or
// replaced by its HeaderUnbound value; Origin and every other value stay as
// they are. e itself is not modified.
func (r *Registry) DropHeaderBound(e Extras) Extras {
	return Extras{Origin: e.Origin, Values: r.unbind(e.Values, true), Runtime: r.unbind(e.Runtime, true)}
}

func (r *Registry) unbind(values map[string]json.RawMessage, header bool) map[string]json.RawMessage {
	var out map[string]json.RawMessage
	for k, b := range values {
		if c, ok := r.codec(k); ok {
			bound, replacement := c.PartBound, c.Unbound
			if header {
				bound, replacement = c.HeaderBound, c.HeaderUnbound
			}
			if bound {
				if replacement == nil {
					continue
				}
				b = replacement
			}
		}
		if out == nil {
			out = make(map[string]json.RawMessage, len(values))
		}
		out[k] = b
	}
	return out
}
