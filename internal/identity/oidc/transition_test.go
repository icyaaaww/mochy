package oidc

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/identity/oidc/oidctest"
)

func TestAlternateLoginSources(t *testing.T) {
	g := newRig(t)
	alias := g.idp.Alias()
	p := g.provider(func(c *Config) { c.SameInstanceAlternateIssuer = alias.URL() })
	alt := p.alternate()
	if _, err := alt.verify(t.Context(), alias.IDToken("member")); err != nil {
		t.Fatal(err)
	}
	if _, err := alt.verify(t.Context(), g.idp.IDToken("member")); !errors.Is(err, identity.ErrRejected) {
		t.Fatal("shared keys must not replace issuer validation")
	}
	other := oidctest.New(t, g.clock.Now)
	separate := g.provider(func(c *Config) { c.SameInstanceAlternateIssuer = other.URL() })
	if _, err := separate.alternate().verify(t.Context(), other.IDToken("member")); !errors.Is(err, identity.ErrRejected) {
		t.Fatal("unrelated signing authority")
	}
	if p.stateKey("state") == alt.stateKey("state") || alt.stateKey("state") == g.p.stateKey("state") {
		t.Fatal("login states must be scoped to the selected flow")
	}
}

func TestAlternateConfiguration(t *testing.T) {
	c := Config{Issuer: "https://one.example", ClientID: "test", RedirectURL: "https://app.example/api/auth/callback"}
	for _, raw := range []string{c.Issuer, "http://other.example", "https://other.example?test", "https://user@other.example"} {
		c.SameInstanceAlternateIssuer = raw
		if !errors.Is(Check(c), ErrConfig) {
			t.Fatal("invalid alternate configuration")
		}
	}
	c.SameInstanceAlternateIssuer = "https://other.example"
	if err := Check(c); err != nil {
		t.Fatal(err)
	}
	c.RedirectURL = "https://app.example/custom"
	if !errors.Is(Check(c), ErrConfig) {
		t.Fatal("unexpected callback path")
	}
	md := metadata{Issuer: c.Issuer, AuthURL: c.Issuer + "/authorize", TokenURL: c.Issuer + "/token", JWKSURL: c.Issuer + "/keys", UserInfoURL: c.Issuer + "/info"}
	if !md.localEndpoints() {
		t.Fatal("valid discovery rejected")
	}
	md.TokenURL = c.SameInstanceAlternateIssuer + "/token"
	if md.localEndpoints() {
		t.Fatal("mixed discovery")
	}
}

func TestPrimaryLoginSurvivesAlternateToggle(t *testing.T) {
	g := newRig(t)
	alias := g.idp.Alias()
	enabled := g.provider(func(c *Config) { c.SameInstanceAlternateIssuer = alias.URL() })
	for _, pair := range [][2]*Provider{{g.p, enabled}, {enabled, g.p}} {
		const path = "/chat/c/example#login-1234"
		r := g.callbackFor(g.begin(pair[0], path), "member")
		if got := serveRoute(pair[1], r); got.Code != 302 || got.Header().Get("Location") != frontend+path || cookieOf(got.Result(), SessionCookie) == nil {
			t.Fatal("primary login interrupted")
		}
	}
}

func TestBrowserLoginChoice(t *testing.T) {
	g := newRig(t)
	alias := g.idp.Alias()
	enabled := g.provider(func(c *Config) { c.SameInstanceAlternateIssuer = alias.URL() })
	const choose = "/auth/login?choose=1&return_to="
	for _, target := range []string{"/chat", "/chat/c/thread", "/chat/settings/devices#login-1234"} {
		req := httptest.NewRequest(http.MethodGet, choose+url.QueryEscape(target), nil)
		page := serveRoute(enabled, req)
		if page.Code != 200 || page.Header().Get("Cache-Control") != "no-store" ||
			page.Header().Get("Referrer-Policy") != "no-referrer" || len(page.Result().Cookies()) != 0 ||
			!strings.Contains(page.Body.String(), "使用旧站登录") || !strings.Contains(page.Body.String(), "继续登录") {
			t.Fatal("browser choice missing or already started a login")
		}
		w := serveRoute(g.p, req)
		if w.Code != 302 || !strings.HasPrefix(w.Header().Get("Location"), g.idp.URL()+"/") {
			t.Fatal("single issuer must skip choice")
		}
		cb := serveRoute(g.p, g.callbackFor(w, "member"))
		if cb.Code != 302 || cb.Header().Get("Location") != frontend+target {
			t.Fatal("single issuer lost return target")
		}
	}
	// The direct API still starts the primary login immediately.
	g.begin(enabled, "/chat")
}
