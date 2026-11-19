package identitytest

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mochyai/mochy/internal/identity"
)

// browserGrant runs for providers that implement identity.BrowserGrant:
// the granted cookie is HttpOnly and SameSite=Strict, authenticates a
// same-origin request, and is refused on a cross-site one.
func browserGrant(t *testing.T, e Env) {
	g, ok := e.Provider.(identity.BrowserGrant)
	e.NotApplicable.Need(t, "BrowserGrant", ok)
	w := httptest.NewRecorder()
	if err := g.Grant(w, e.Request()); err != nil {
		t.Fatalf("Grant on an accepted request: %v", err)
	}
	cs := w.Result().Cookies()
	if len(cs) != 1 {
		t.Fatalf("Grant set %d cookies, want 1", len(cs))
	}
	c := cs[0]
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
		t.Fatalf("cookie %+v: want HttpOnly, SameSite=Strict, Path=/", c)
	}
	with := func(h map[string]string) *http.Request {
		r := e.Request()
		r.AddCookie(c)
		for k, v := range h {
			r.Header.Set(k, v)
		}
		return r
	}
	self := "http://" + e.Request().Host
	for _, tc := range []struct {
		name string
		h    map[string]string
		want string
	}{
		{"no origin", nil, "ok"},
		{"own origin", map[string]string{"Origin": self, "Sec-Fetch-Site": "same-origin"}, "ok"},
		{"cross-site origin", map[string]string{"Origin": "https://evil.example"}, "rejected"},
		{"null origin", map[string]string{"Origin": "null"}, "rejected"},
		{"same-site, other port", map[string]string{"Origin": self + "1"}, "rejected"},
		{"fetch cross-site", map[string]string{"Sec-Fetch-Site": "cross-site"}, "rejected"},
		{"fetch same-site", map[string]string{"Sec-Fetch-Site": "same-site"}, "rejected"},
	} {
		expect(t, tc.name, authenticate(e.Provider, with(tc.h)), tc.want)
	}
}
