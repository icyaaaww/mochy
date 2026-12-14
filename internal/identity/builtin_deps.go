package identity

import (
	"context"
	"time"
)

// Sessions are the deployment's own sessions: a provider proves who the
// subject is once, at login, and from then on a request carries only the
// session's token. identity/app's Sessions satisfies it. Every error
// matches ErrRejected or ErrUndetermined.
type Sessions interface {
	// Start registers the subject on first sight, fills the profile fields
	// the account still lacks from ext.Profile, and begins a session. It
	// returns the session's token, which is never stored, and the latest
	// it can live.
	Start(ctx context.Context, ext External) (token string, expires time.Time, err error)
	// StartTransition keeps accounts under primary. The alternate login
	// can only reach an existing binding after both issuers verified it.
	StartTransition(ctx context.Context, ext External, primary, alternate string) (string, time.Time, error)
	// Verify returns the External of a live session token, renewing its
	// idle expiry at most once a day; ext.SessionID and ext.Expires are set.
	Verify(ctx context.Context, token string) (External, error)
	// End deletes the session of token; an unknown token is not an error.
	End(ctx context.Context, token string) error
}

// LoginState is what an interactive login keeps between sending the
// browser to the IdP and its callback: the PKCE verifier and where to land.
type LoginState struct {
	Verifier, ReturnTo string
	ExpiresAt          time.Time
}

// LoginStates keeps one-time login states in the store, so a callback may
// reach any process of a deployment; identity/data implements it.
type LoginStates interface {
	// Put stores st under state (only its hash is kept) and drops the
	// states that expired by now.
	Put(ctx context.Context, state string, st LoginState, now time.Time) error
	// Take deletes and returns the state when it is still valid at now; of
	// concurrent Takes one succeeds. A missing or expired state is
	// ErrRejected; a store failure is ErrUndetermined.
	Take(ctx context.Context, state string, now time.Time) (LoginState, error)
}

// BuiltinDeps is what host hands an identity provider after the store
// opens: oidc takes Sessions and LoginStates, builtin's login will take
// Sessions, local takes nothing.
type BuiltinDeps struct {
	Sessions    Sessions
	LoginStates LoginStates
}
