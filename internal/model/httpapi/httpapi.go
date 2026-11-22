// Package httpapi serves the model REST API: channels, the catalog, the
// model listing, route preview and capabilities for users, and the same
// channel and catalog routes plus the keyring check for
// admins under /admin. User routes act on Owner(principal); admin routes
// pass identity.RequireAdmin and act on System. Authentication is
// identity/httpmw's job; host mounts the handler behind it.
package httpapi

import (
	"context"
	"net/http"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// Services are the use cases the handlers call.
type Services struct {
	Channels *app.Channels
	Catalog  *app.Catalog
	Router   *app.Router
	Remote   *app.Probe
	Keyring  *app.KeyringCheck
	Settings *app.Settings
}

// caller is the authenticated principal and the scope a route acts on.
type caller struct {
	owner kernel.OwnerID
	scope domain.Scope
}

// scopeFunc resolves the caller of one route group.
type scopeFunc func(ctx context.Context) (caller, error)

func userScope(ctx context.Context) (caller, error) {
	p, ok := identity.PrincipalFrom(ctx)
	if !ok || p.Owner == "" {
		return caller{}, errUnauthenticated
	}
	return caller{owner: p.Owner, scope: domain.OwnerScope(p.Owner)}, nil
}

func adminScope(ctx context.Context) (caller, error) {
	p, ok := identity.PrincipalFrom(ctx)
	if !ok {
		return caller{}, errUnauthenticated
	}
	if err := identity.RequireAdmin(ctx); err != nil {
		return caller{}, err
	}
	return caller{owner: p.Owner, scope: domain.SystemScope()}, nil
}

// Handler returns the model routes. It registers nothing globally; host
// mounts it.
func Handler(s Services) http.Handler {
	mux := http.NewServeMux()
	for _, g := range []struct {
		prefix string
		scope  scopeFunc
	}{{"", userScope}, {"/admin", adminScope}} {
		ch := channelRoutes{svc: s.Channels, remote: s.Remote, scope: g.scope}
		ch.register(mux, g.prefix+"/channels")
		cat := catalogRoutes{svc: s.Catalog, scope: g.scope}
		cat.register(mux, g.prefix+"/catalog")
	}
	models := modelRoutes{catalog: s.Catalog, router: s.Router}
	models.register(mux)
	if s.Settings != nil {
		rp := routingPolicyRoutes{svc: s.Settings}
		rp.register(mux)
	}
	admin := adminRoutes{keyring: s.Keyring}
	admin.register(mux)
	return mux
}
