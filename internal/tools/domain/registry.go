package domain

import (
	"fmt"
	"regexp"

	"github.com/mochyai/mochy/internal/tool"
)

var namePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)

// ValidName is the only implementation of the tool name rule.
func ValidName(name string) bool { return namePattern.MatchString(name) }

// ToolShape is what the app found by asserting the tool's runtime shape.
// Intent means the tool implements toolrt.Intent: it only encodes what
// its owner does later, so no call of it runs that could go to the
// background. Any other tool can: a Resumable one as a process in the
// World, the rest in this process.
type ToolShape struct{ Intent bool }

// Entry is one registered tool. Info is the model-facing description, kept
// opaque so the domain stays free of eino.
type Entry[I any] struct {
	Name   tool.ToolName
	Info   I
	Traits tool.Traits
	Shape  ToolShape
}

// Registry is the process-local tool registry. It is open until Freeze and
// read-only afterwards; reads need no lock because registration finishes
// before any concurrent use.
type Registry[I any] struct {
	entries map[tool.ToolName]Entry[I]
	frozen  bool
}

// NewRegistry returns an open, empty registry.
func NewRegistry[I any]() *Registry[I] {
	return &Registry[I]{entries: map[tool.ToolName]Entry[I]{}}
}

// Register adds a tool after checking its name, uniqueness, the frozen
// state, its traits and its shape, in that order.
func (r *Registry[I]) Register(name string, info I, t tool.Traits, s ToolShape) error {
	if !ValidName(name) {
		return fmt.Errorf("%w: %q", ErrInvalidToolName, name)
	}
	n := tool.ToolName(name)
	if _, dup := r.entries[n]; dup {
		return fmt.Errorf("%w: %q", ErrDuplicateTool, name)
	}
	if r.frozen {
		return ErrRegistryFrozen
	}
	if t.Idempotent == tool.Unset || t.Yieldable == tool.Unset || t.ConcurrentSafe == tool.Unset || t.Group == "" {
		return fmt.Errorf("%w: %q", ErrTraitsUndeclared, name)
	}
	if t.Yieldable == tool.Yes && s.Intent {
		return fmt.Errorf("%w: %q is yieldable but only encodes an intent", ErrToolShape, name)
	}
	if t.Defers == tool.DeferQuestion && t.ConcurrentSafe == tool.Yes {
		return fmt.Errorf("%w: %q defers a question and must not be concurrent-safe", ErrToolShape, name)
	}
	r.entries[n] = Entry[I]{Name: n, Info: info, Traits: t, Shape: s}
	return nil
}

// Freeze ends registration; it cannot be undone.
func (r *Registry[I]) Freeze() { r.frozen = true }

// Lookup returns the entry registered under name.
func (r *Registry[I]) Lookup(name string) (Entry[I], bool) {
	e, ok := r.entries[tool.ToolName(name)]
	return e, ok
}

// All returns every entry in name order.
func (r *Registry[I]) All() []Entry[I] {
	out := make([]Entry[I], 0, len(r.entries))
	for _, e := range r.entries {
		out = append(out, e)
	}
	sortEntries(out)
	return out
}
