package identity

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/kernel"
)

// ErrNotAdmin reports a caller that is not an admin, including a ctx that
// carries no Principal at all.
var ErrNotAdmin = errors.New("identity: not admin")

type principalKey struct{}

// WithPrincipal returns ctx carrying p. Only identity/httpmw calls it, after
// authentication and Resolve.
func WithPrincipal(ctx context.Context, p kernel.Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom returns the caller ctx carries and whether there is one.
func PrincipalFrom(ctx context.Context) (kernel.Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(kernel.Principal)
	return p, ok
}

type externalKey struct{}

// WithExternal returns ctx carrying the verified External of its
// Principal. Only identity/httpmw calls it, with WithPrincipal.
func WithExternal(ctx context.Context, ext External) context.Context {
	return context.WithValue(ctx, externalKey{}, ext)
}

// ExternalFrom returns the External ctx carries and whether there is one;
// a stream authenticated by ticket carries none.
func ExternalFrom(ctx context.Context) (External, bool) {
	ext, ok := ctx.Value(externalKey{}).(External)
	return ext, ok
}

// RequireAdmin returns nil only when ctx carries an admin Principal.
func RequireAdmin(ctx context.Context) error {
	if p, ok := PrincipalFrom(ctx); ok && p.Admin {
		return nil
	}
	return ErrNotAdmin
}
