package app

import (
	"fmt"
	"slices"

	"github.com/mochyai/mochy/internal/work/domain"
)

// KindReg registers a kind at startup. Spec.FenceKey declares the fence
// key; MaxConcurrent bounds the attempts this process runs at once. The
// Terminal hook needs a store.Tx, so the host registers it in the data
// layer, not here.
type KindReg struct {
	Name          domain.KindName
	Spec          domain.KindSpec
	Handler       Handler
	MaxConcurrent int
	TraceParent   func(payload []byte) string
}

// Unbounded is the MaxConcurrent of a kind the old worker launched without
// a bound (910e189 internal/biz/task/worker.go:193-202); it only stops a
// runaway.
const Unbounded = 1 << 16

// Registry is the in-process kind table. It is filled before the worker
// starts and only read afterwards, so it takes no lock.
type Registry struct {
	kinds map[domain.KindName]KindReg
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{kinds: map[domain.KindName]KindReg{}}
}

// Register is the RegisterKind use case: it validates the spec and rejects
// a duplicate name.
func (r *Registry) Register(k KindReg) error {
	if err := domain.ValidateSpec(k.Spec); err != nil {
		return fmt.Errorf("kind %s: %w", k.Name, err)
	}
	if k.Name == "" || k.Handler == nil || k.MaxConcurrent <= 0 {
		return fmt.Errorf("kind %q: %w: name, handler and max concurrent are required", k.Name, domain.ErrInvalidSpec)
	}
	if _, dup := r.kinds[k.Name]; dup {
		return fmt.Errorf("kind %s: %w: already registered", k.Name, domain.ErrInvalidSpec)
	}
	r.kinds[k.Name] = k
	return nil
}

// Lookup returns the registration of kind or domain.ErrUnknownKind.
func (r *Registry) Lookup(kind domain.KindName) (KindReg, error) {
	k, ok := r.kinds[kind]
	if !ok {
		return KindReg{}, fmt.Errorf("%w: %s", domain.ErrUnknownKind, kind)
	}
	return k, nil
}

// Spec returns the spec of kind; workdata.Options.Kinds takes this method.
func (r *Registry) Spec(kind domain.KindName) (domain.KindSpec, error) {
	k, err := r.Lookup(kind)
	return k.Spec, err
}

// Specs returns every spec, for Purge.
func (r *Registry) Specs() map[domain.KindName]domain.KindSpec {
	m := make(map[domain.KindName]domain.KindSpec, len(r.kinds))
	for n, k := range r.kinds {
		m[n] = k.Spec
	}
	return m
}

// Names returns the registered kinds in sorted order.
func (r *Registry) Names() []domain.KindName {
	names := make([]domain.KindName, 0, len(r.kinds))
	for n := range r.kinds {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// KindLookup resolves a kind to its spec (including FenceKey); a
// Registry's Spec method satisfies it.
type KindLookup func(domain.KindName) (domain.KindSpec, error)
