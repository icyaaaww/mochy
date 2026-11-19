package identitytest_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/identity/identitytest"
	"github.com/mochyai/mochy/internal/testkit/contract"
)

// cookieProvider is fakeProvider whose login also keeps the token in the
// session cookie "sid", which Authenticate reads when no Authorization
// header is sent. bad makes its login cookie script-readable.
type cookieProvider struct {
	fakeProvider
	bad bool
}

func (p cookieProvider) Authenticate(ctx context.Context, r *http.Request) (identity.External, error) {
	if c, err := r.Cookie("sid"); err == nil && r.Header.Get("Authorization") == "" {
		r = r.Clone(ctx)
		r.Header.Set("Authorization", "Bearer "+c.Value)
	}
	return p.fakeProvider.Authenticate(ctx, r)
}

func (p cookieProvider) Routes() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "sid", Value: p.b.issue(), Path: "/", HttpOnly: !p.bad, SameSite: http.SameSiteStrictMode})
	})
}

func cookieEnv(bad bool) identitytest.Fixture {
	return func(t *testing.T) identitytest.Env {
		b := &backend{now: time.Unix(1_700_000_000, 0), sessions: map[string]time.Time{}}
		p := cookieProvider{fakeProvider{b}, bad}
		return identitytest.Env{
			Provider: p,
			Other:    p,
			NotApplicable: contract.NotApplicable{
				"Invalid":      "a cookie session has no provider-specific refusals beyond the common ones",
				"Break":        "the fake's backend is in memory; the session checks need no outage",
				"Stall":        "the fake's backend is in memory; the session checks need no stall",
				"Logout":       "the session checks end with the login; TestRunFake covers logout",
				"BrowserGrant": "the session comes from the login route only",
				"Logs":         "the fake logs nothing",
			},
			Request:          func() *http.Request { return httptest.NewRequest(http.MethodGet, "http://localhost/x", nil) },
			Issue:            func(*testing.T) string { return b.issue() },
			SessionCookies:   []string{"sid"},
			CredentialCookie: "sid",
			RouteRequests: func(*testing.T) []*http.Request {
				return []*http.Request{httptest.NewRequest(http.MethodGet, "/auth/callback", nil)}
			},
			Expire: func(*testing.T) { b.mu.Lock(); b.now = b.now.Add(2 * time.Hour); b.mu.Unlock() },
		}
	}
}

// TestRunSessionCookie: a provider whose login sets its declared session
// cookie with HttpOnly, SameSite and Path=/ passes, and the cookie it
// reads authenticates like a bearer.
func TestRunSessionCookie(t *testing.T) {
	if os.Getenv("IDENTITYTEST_BAD_COOKIE") == "1" {
		identitytest.Run(t, cookieEnv(true))
		return
	}
	identitytest.Run(t, cookieEnv(false))
}

// TestRunSessionCookieCatchesScriptReadable: the same provider with a
// cookie script can read fails no_set_cookie. A failing suite ends its
// test, so it runs in a child process.
func TestRunSessionCookieCatchesScriptReadable(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestRunSessionCookie$", "-test.v")
	cmd.Env = append(os.Environ(), "IDENTITYTEST_BAD_COOKIE=1")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "--- FAIL: TestRunSessionCookie/no_set_cookie") {
		t.Fatalf("child err = %v; want no_set_cookie to fail\n%s", err, out)
	}
}
