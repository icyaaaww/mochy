// Package identity is the identity seam: the single source of the
// authentication signature, the External identity a provider verifies, the
// ports the builtin provider depends on, and the Principal guard other
// contexts use. Providers live in sibling packages (identity/local,
// identity/builtin, identity/oidc); mapping an External to an Owner and
// deciding Admin happen once, in identity/app.
package identity

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Every error a provider returns matches exactly one of these with errors.Is.
var (
	// ErrRejected: the credential is missing, invalid, expired or revoked;
	// the request belongs to nobody (401).
	ErrRejected = errors.New("identity: rejected")
	// ErrUndetermined: the provider cannot decide right now, e.g. the IdP,
	// JWKS or store is unreachable (503 with Retry-After).
	ErrUndetermined = errors.New("identity: undetermined")
	// ErrStreamDeadline is the context cancellation cause StreamMiddleware
	// sets when a long-lived stream reaches its connection deadline or its
	// session is revoked, so stream handlers can distinguish a server-ended
	// stream from a client disconnect.
	ErrStreamDeadline = errors.New("identity: stream deadline reached")
)

// ProfileClaims are what a provider reported about the subject at login.
// They only fill what the account still lacks; the deployment maintains
// the profile after that (see Sessions.Start).
type ProfileClaims struct {
	DisplayName, Email string
	EmailVerified      bool
	// Picture is the avatar the provider published, already fetched; nil
	// when it has none or it could not be read.
	Picture *Picture
}

// Picture is an image a provider handed over at login.
type Picture struct {
	ContentType string
	Data        []byte
}

// External is an identity a provider has verified. It carries no Owner and
// no Admin decision.
type External struct {
	// Issuer namespaces Subject: "single" for both single-user providers,
	// the issuer URL for oidc.
	Issuer string
	// Subject is stable within Issuer and never reused.
	Subject string
	// SessionID names the deployment session the request carries, to end
	// its long-lived connections when it is revoked; local leaves it empty.
	SessionID string
	Profile   ProfileClaims
	// Expires is when the credential stops being accepted; zero when it
	// does not expire (local's launch token).
	Expires time.Time
}

// Authenticator is the only authentication signature. It reads the
// credential from the Authorization header or, on a same-origin request,
// from the provider's one session cookie (see Credential); never the
// query. It is safe for concurrent use.
type Authenticator interface {
	Authenticate(ctx context.Context, r *http.Request) (External, error)
}

// Provider is the authentication method a deployment form uses.
type Provider interface {
	Authenticator
	// ID is "local", "builtin" or "oidc"; host reports it in /capabilities.
	ID() string
	// Routes is mounted under /api/auth/; nil when there is no interactive login.
	Routes() http.Handler
}

// BrowserGrant is optional on a Provider: host calls Grant before serving
// the frontend page, so a browser that cannot attach a bearer gets a
// credential. Grant may write a cookie header, or answer the request itself
// (a redirect to a login page) and return an error; on an error host
// stops serving the page. Only identity/local implements it.
type BrowserGrant interface {
	Grant(w http.ResponseWriter, r *http.Request) error
}

// AccountRoutes serves the old frontend's signed-in account routes
// (/auth/userinfo and the avatar routes) of a deployment with an
// interactive login. host mounts the handler under /api/ with the prefix
// stripped, behind Middleware, at each of Patterns.
type AccountRoutes interface {
	AccountRoutes() (patterns []string, h http.Handler)
}

// RevokedHint is the Hint topic identity publishes, in the same transaction
// as a session row's deletion, with the session's SessionID as payload.
const RevokedHint = "identity.session-revoked"
