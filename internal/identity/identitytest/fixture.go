// Package identitytest is the contract suite every identity.Provider runs.
package identitytest

import (
	"net/http"
	"testing"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/testkit/contract"
)

// Fixture builds a fresh, isolated environment. Run calls it once per case,
// so a case may break the backend or advance the clock without affecting
// others.
type Fixture func(t *testing.T) Env

// The optional capabilities: the hooks of Env by field name, Routes (the
// provider serves login routes) and BrowserGrant (it implements
// identity.BrowserGrant). A provider without one names it in
// Env.NotApplicable with the reason; a nil hook that is not declared fails
// the cases that need it.
var capabilities = []string{"Other", "Invalid", "Routes", "Expire", "Break", "Stall", "Logout", "Logs", "BrowserGrant"}

// Env is one provider under test and the hooks the suite drives it with.
type Env struct {
	Provider identity.Provider
	// Other is a second instance sharing Provider's backend. Without it,
	// cross_instance does not run and logout_revokes checks Provider only.
	Other identity.Provider
	// NotApplicable names the optional capabilities the provider lacks, with
	// why (see capabilities).
	NotApplicable contract.NotApplicable

	// Request returns a request the provider accepts apart from the
	// credential (for local: loopback RemoteAddr and a valid Host). It must
	// carry no Authorization header.
	Request func() *http.Request
	// Issue returns a fresh valid bearer token (without "Bearer "), through
	// a login round trip or by signing one.
	Issue func(t *testing.T) string
	// Invalid lists provider-specific requests that must be rejected: wrong
	// audience, non-loopback source, bad Host, a launch token from before a
	// restart. Each builds a new request.
	Invalid map[string]func(t *testing.T) *http.Request
	// RouteRequests returns requests covering every route of
	// Provider.Routes(), including a successful login. Required when Routes
	// is non-nil.
	RouteRequests func(t *testing.T) []*http.Request
	// SessionCookies are the cookies Routes may set: names, or name
	// prefixes ending in "*"; nil means Routes sets none. Each must be
	// HttpOnly, SameSite Lax or Strict, and Path=/. Deleting a cookie
	// (Max-Age < 0) carries no credential and is always allowed.
	SessionCookies []string
	// CredentialCookie is the one of SessionCookies Authenticate reads in
	// place of a bearer, on a same-origin request; Routes must set it
	// SameSite=Strict. Every other cookie stays ambient.
	CredentialCookie string

	// Expire advances the injected clock past every credential issued so far.
	Expire func(t *testing.T)
	// Break makes the backend (the session store) unreachable.
	Break func(t *testing.T)
	// Stall makes the next backend call block until its ctx ends. Without
	// it, ctx_cancel_prompt checks an already cancelled ctx only.
	Stall func(t *testing.T)
	// Logout revokes token through Provider.
	Logout func(t *testing.T, token string)

	// Secrets are further values that must never appear in errors or logs
	// (passwords, launch tokens). Tokens from Issue are always checked.
	Secrets []string
	// Logs returns everything the provider has logged.
	Logs func() string
}
