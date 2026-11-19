package identitytest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func validRoundTrip(t *testing.T, e Env) {
	token := e.Issue(t)
	first := authenticate(e.Provider, withBearer(e.Request(), token))
	expect(t, "valid token", first, "ok")
	if first.ext.Issuer == "" || first.ext.Subject == "" {
		t.Fatalf("External %+v has empty Issuer or Subject", first.ext)
	}
	for i := range 10 {
		o := authenticate(e.Provider, withBearer(e.Request(), token))
		if o.key() != first.key() {
			t.Fatalf("call %d: got %s, first call %s", i, o.key(), first.key())
		}
	}
}

func missingCredentialRejected(t *testing.T, e Env) {
	expect(t, "no Authorization header", authenticate(e.Provider, e.Request()), "rejected")
	r := e.Request()
	r.Header.Set("Authorization", "Bearer ")
	expect(t, "empty bearer", authenticate(e.Provider, r), "rejected")
}

// ambientNames covers the cookie and query names a provider might be
// tempted to read.
var ambientNames = []string{"token", "access_token", "session", "auth", "ticket", "mochy_session"}

func ambientCredentialIgnored(t *testing.T, e Env) {
	token := e.Issue(t)
	if e.CredentialCookie != "" {
		r := e.Request()
		r.AddCookie(&http.Cookie{Name: e.CredentialCookie, Value: token})
		expect(t, "credential cookie", authenticate(e.Provider, r), "ok")
		r = e.Request()
		r.AddCookie(&http.Cookie{Name: e.CredentialCookie, Value: tamper(token)})
		expect(t, "tampered credential cookie", authenticate(e.Provider, r), "rejected")
	}
	for _, name := range ambientNames {
		if name == e.CredentialCookie {
			continue
		}
		for _, v := range []string{token, "Bearer " + token} {
			r := e.Request()
			r.AddCookie(&http.Cookie{Name: name, Value: v})
			expect(t, "cookie "+name, authenticate(e.Provider, r), "rejected")

			r = e.Request()
			q := r.URL.Query()
			q.Set(name, v)
			r.URL.RawQuery = q.Encode()
			expect(t, "query "+name, authenticate(e.Provider, r), "rejected")
		}
	}
}

func noSetCookie(t *testing.T, e Env) {
	h := e.Provider.Routes()
	e.NotApplicable.Need(t, "Routes", h != nil)
	if e.RouteRequests == nil {
		t.Fatal("provider has routes but the fixture does not provide RouteRequests")
	}
	for _, r := range e.RouteRequests(t) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		for _, c := range w.Result().Cookies() {
			if c.MaxAge < 0 {
				continue
			}
			if !declared(e.SessionCookies, c.Name) {
				t.Fatalf("%s %s set cookie %q, not a declared session cookie", r.Method, r.URL.Path, c.Name)
			}
			if !c.HttpOnly || c.Path != "/" || (c.SameSite != http.SameSiteLaxMode && c.SameSite != http.SameSiteStrictMode) {
				t.Fatalf("%s %s cookie %+v: want HttpOnly, SameSite Lax or Strict, Path=/", r.Method, r.URL.Path, c)
			}
			if c.Name == e.CredentialCookie && c.SameSite != http.SameSiteStrictMode {
				t.Fatalf("%s %s credential cookie %+v: want SameSite=Strict", r.Method, r.URL.Path, c)
			}
		}
	}
}

// declared reports whether name is one of names or starts with one of
// its prefixes ending in "*".
func declared(names []string, name string) bool {
	for _, n := range names {
		if p, ok := strings.CutSuffix(n, "*"); ok && strings.HasPrefix(name, p) || n == name {
			return true
		}
	}
	return false
}

func tamperedOrExpiredRejected(t *testing.T, e Env) {
	token := e.Issue(t)
	expect(t, "tampered", authenticate(e.Provider, withBearer(e.Request(), tamper(token))), "rejected")
	expect(t, "truncated", authenticate(e.Provider, withBearer(e.Request(), token[:len(token)/2])), "rejected")
	r := e.Request()
	r.Header.Set("Authorization", "Basic "+token)
	expect(t, "wrong scheme", authenticate(e.Provider, r), "rejected")
	if !e.NotApplicable.Has(t, "Expire", e.Expire != nil) {
		return
	}
	e.Expire(t)
	expect(t, "expired", authenticate(e.Provider, withBearer(e.Request(), token)), "rejected")
}

func invalidRejected(t *testing.T, e Env) {
	e.NotApplicable.Need(t, "Invalid", len(e.Invalid) > 0)
	for name, build := range e.Invalid {
		expect(t, name, authenticate(e.Provider, build(t)), "rejected")
	}
}

// failingRequests builds every request the fixture says must fail, for
// the classification and leak checks.
func failingRequests(t *testing.T, e Env, token string) map[string]*http.Request {
	rs := map[string]*http.Request{
		"missing":   e.Request(),
		"tampered":  withBearer(e.Request(), tamper(token)),
		"truncated": withBearer(e.Request(), token[:len(token)/2]),
		"garbage":   withBearer(e.Request(), strings.Repeat("x", 64)),
	}
	for name, build := range e.Invalid {
		rs["invalid "+name] = build(t)
	}
	return rs
}
