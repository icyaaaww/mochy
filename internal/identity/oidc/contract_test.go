package oidc

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/mochyai/mochy/internal/identity/identitytest"
	"github.com/mochyai/mochy/internal/identity/oidc/oidctest"
	"github.com/mochyai/mochy/internal/testkit/contract"
)

// TestContract runs the identity contract suite: the credential is the
// deployment session a login through the real routes starts; a second
// instance shares the issuer, state and session stores (cross_instance,
// logout_revokes); the session store can break or stall; the session
// cookie is the credential, the state cookies are the login's.
func TestContract(t *testing.T) {
	identitytest.Run(t, func(t *testing.T) identitytest.Env {
		g := newRig(t)
		other := newRig(t)
		foreign := other.signIn("u-foreign")
		cross := func(h map[string]string) func(*testing.T) *http.Request {
			return func(t *testing.T) *http.Request {
				r := withCookies(request(), SessionCookie, g.signIn("u-cross"))
				for k, v := range h {
					r.Header.Set(k, v)
				}
				return r
			}
		}
		return identitytest.Env{
			Provider:      g.p,
			NotApplicable: contract.NotApplicable{"BrowserGrant": "the login route sets the session cookie; there is no grant"},
			Other:         g.provider(),
			Request:       request,
			Issue:         func(*testing.T) string { return g.signIn("u-issued") },
			Invalid: map[string]func(*testing.T) *http.Request{
				"another deployment's session": func(*testing.T) *http.Request { return bearer(foreign) },
				"the IdP's ID token":           func(*testing.T) *http.Request { return bearer(g.idp.IDToken("u1")) },
				"the old id_token cookie": func(*testing.T) *http.Request {
					return withCookies(request(), "id_token", g.idp.IDToken("u1"))
				},
				"session cookie, cross-site origin": cross(map[string]string{"Origin": "https://evil.example"}),
				"session cookie, same-site sibling": cross(map[string]string{"Sec-Fetch-Site": "same-site"}),
				"session cookie, cross-site WS":     cross(map[string]string{"Origin": "https://evil.example", "Upgrade": "websocket"}),
			},
			RouteRequests: func(t *testing.T) []*http.Request {
				return []*http.Request{
					httptest.NewRequest(http.MethodGet, "/auth/login", nil),
					g.login("u-route", ""),
					httptest.NewRequest(http.MethodPost, "/auth/logout", nil),
				}
			},
			SessionCookies:   []string{SessionCookie, StateCookiePrefix + "*"},
			CredentialCookie: SessionCookie,
			Expire:           func(*testing.T) { g.advance(2 * sessionTTL) },
			Break:            func(*testing.T) { g.sessions.mu.Lock(); g.sessions.down = true; g.sessions.mu.Unlock() },
			Stall:            func(*testing.T) { g.sessions.mu.Lock(); g.sessions.stall = true; g.sessions.mu.Unlock() },
			Logout: func(t *testing.T, tok string) {
				r := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
				r.Header.Set("Authorization", "Bearer "+tok)
				if w := serveRoute(g.p, r); w.Code != http.StatusOK {
					t.Fatalf("logout = %d", w.Code)
				}
			},
			Logs: g.logs.String,
		}
	})
}

// unsigned is a JWT with alg "none" for issuer.
func unsigned(issuer string) string {
	enc := base64.RawURLEncoding.EncodeToString
	payload := `{"iss":"` + issuer + `","sub":"u1","aud":"` + oidctest.ClientID + `","exp":` +
		"9999999999" + `}`
	return enc([]byte(`{"alg":"none","typ":"JWT"}`)) + "." + enc([]byte(payload)) + "."
}

// hmacSigned is a JWT signed with HS256, an algorithm the issuer does not
// publish.
func hmacSigned(t *testing.T, issuer string) string {
	s, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.HS256, Key: []byte(strings.Repeat("k", 32))}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := jwt.Signed(s).Claims(jwt.Claims{Issuer: issuer, Subject: "u1", Audience: jwt.Audience{oidctest.ClientID},
		Expiry: jwt.NewNumericDate(start.Add(time.Hour))}).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return tok
}
