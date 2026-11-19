package execenv

import (
	"context"
	"fmt"
)

// Registry opens a world with the provider its Ref names: the providers a
// deployment links, by Ref.Provider.
type Registry map[string]Provisioner

// Open opens ref with its provider; a provider the registry does not hold
// is ErrNotFound.
func (r Registry) Open(ctx context.Context, ref Ref) (World, error) {
	p, ok := r[ref.Provider]
	if !ok {
		return nil, fmt.Errorf("%w: provider %q", ErrNotFound, ref.Provider)
	}
	return p.Open(ctx, ref)
}

// Deferrer is a provider whose worlds may be unreachable for a while, which
// keeps a release of key for when its world is reachable again. It works
// from ref alone, without reaching the world.
type Deferrer interface {
	DeferRelease(ctx context.Context, ref Ref, key StartKey) error
}

// DeferRelease keeps a release of key with ref's provider; one that cannot
// keep it is ErrUnsupported.
func (r Registry) DeferRelease(ctx context.Context, ref Ref, key StartKey) error {
	d, ok := r[ref.Provider].(Deferrer)
	if !ok {
		return fmt.Errorf("%w: provider %q keeps no release", ErrUnsupported, ref.Provider)
	}
	return d.DeferRelease(ctx, ref, key)
}
