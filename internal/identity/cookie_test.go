package identity_test

import (
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mochyai/mochy/internal/identity"
)

// TestSameOrigin is the one browser rule: Sec-Fetch-Site, when sent, is
// same-origin; Origin, when sent, is the request's own scheme and Host or
// the configured site (a TLS proxy forwards plain HTTP, so the request's
// own scheme is http); neither header counts as same-origin (older iOS
// Safari on a same-origin GET).
func TestSameOrigin(t *testing.T) {
	const site = "https://devops.example"
	for _, c := range []struct {
		name   string
		tls    bool
		site   string
		header map[string]string
		want   bool
	}{
		{"neither header", false, "", nil, true},
		{"own origin", false, "", map[string]string{"Origin": "http://api.example"}, true},
		{"own origin over TLS", true, "", map[string]string{"Origin": "https://api.example"}, true},
		{"https origin, plain request, no site", false, "", map[string]string{"Origin": "https://api.example"}, false},
		{"https origin behind a TLS proxy, same-origin fetch, no site", false, "", map[string]string{"Origin": "https://api.example", "Sec-Fetch-Site": "same-origin"}, true},
		{"http origin on TLS request, same-origin fetch, no site", true, "", map[string]string{"Origin": "http://api.example", "Sec-Fetch-Site": "same-origin"}, false},
		{"the site behind a proxy", false, site, map[string]string{"Origin": site, "Sec-Fetch-Site": "same-origin"}, true},
		{"the site, case", false, site, map[string]string{"Origin": "HTTPS://DEVOPS.EXAMPLE"}, true},
		{"another origin", false, site, map[string]string{"Origin": "https://evil.example"}, false},
		{"null origin", false, site, map[string]string{"Origin": "null"}, false},
		{"same-site", false, site, map[string]string{"Sec-Fetch-Site": "same-site"}, false},
		{"cross-site", false, site, map[string]string{"Sec-Fetch-Site": "cross-site"}, false},
		{"typed in", false, site, map[string]string{"Sec-Fetch-Site": "none"}, false},
	} {
		r := httptest.NewRequest(http.MethodGet, "http://api.example/x", nil)
		if c.tls {
			r.TLS = &tls.ConnectionState{}
		}
		for k, v := range c.header {
			r.Header.Set(k, v)
		}
		if got := identity.SameOrigin(r, c.site); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// TestCredential: an Authorization header is the only credential when
// present; otherwise the named cookie, on a same-origin request only.
func TestCredential(t *testing.T) {
	r := func(h map[string]string, cookie string) *http.Request {
		req := httptest.NewRequest(http.MethodGet, "http://api.example/x", nil)
		for k, v := range h {
			req.Header.Set(k, v)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "sid", Value: cookie})
		}
		return req
	}
	for _, c := range []struct {
		name string
		req  *http.Request
		want string
	}{
		{"bearer", r(map[string]string{"Authorization": "bearer tok"}, ""), "tok"},
		{"bearer wins over the cookie", r(map[string]string{"Authorization": "Bearer tok"}, "c"), "tok"},
		{"bearer from another origin", r(map[string]string{"Authorization": "Bearer tok", "Origin": "https://evil.example"}, ""), "tok"},
		{"malformed bearer is no fallback", r(map[string]string{"Authorization": "Basic x"}, "c"), ""},
		{"empty bearer", r(map[string]string{"Authorization": "Bearer "}, "c"), ""},
		{"same-origin cookie", r(nil, "c"), "c"},
		{"cross-origin cookie", r(map[string]string{"Origin": "https://evil.example"}, "c"), ""},
		{"nothing", r(nil, ""), ""},
	} {
		got, err := identity.Credential(c.req, "sid", "")
		if got != c.want || (c.want == "") != errors.Is(err, identity.ErrRejected) {
			t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}

func TestSessionCookieAndSiteOrigin(t *testing.T) {
	c := identity.SessionCookie("sid", "v", 60, true)
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.MaxAge != 60 {
		t.Fatalf("cookie %+v", c)
	}
	for raw, want := range map[string]string{"https://app.example/chat?x=1": "https://app.example", "": "", "/rel": ""} {
		if got := identity.SiteOrigin(raw); got != want {
			t.Errorf("SiteOrigin(%q) = %q, want %q", raw, got, want)
		}
	}
}
