package identitytest_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/identity/identitytest"
	"github.com/mochyai/mochy/internal/testkit/contract"
)

// backend is a fake session store shared by every instance of fakeProvider,
// so the suite can exercise the cross-instance and backend cases.
type backend struct {
	mu       sync.Mutex
	now      time.Time
	sessions map[string]time.Time
	broken   bool
	stall    bool
}

func (b *backend) issue() string {
	buf := make([]byte, 24)
	rand.Read(buf)
	tok := base64.RawURLEncoding.EncodeToString(buf)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sessions[tok] = b.now.Add(time.Hour)
	return tok
}

type fakeProvider struct{ b *backend }

func (p fakeProvider) ID() string { return "fake" }

func (p fakeProvider) Authenticate(ctx context.Context, r *http.Request) (identity.External, error) {
	if ctx.Err() != nil {
		return identity.External{}, identity.ErrUndetermined
	}
	if r.Host != "localhost" {
		return identity.External{}, identity.ErrRejected
	}
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || tok == "" {
		return identity.External{}, identity.ErrRejected
	}
	p.b.mu.Lock()
	broken, stall := p.b.broken, p.b.stall
	p.b.stall = false
	exp, found := p.b.sessions[tok]
	now := p.b.now
	p.b.mu.Unlock()
	if stall {
		<-ctx.Done()
	}
	if broken || ctx.Err() != nil {
		return identity.External{}, identity.ErrUndetermined
	}
	if !found || !now.Before(exp) {
		return identity.External{}, identity.ErrRejected
	}
	return identity.External{Issuer: "single", Subject: "owner", Expires: exp}, nil
}

func (p fakeProvider) Routes() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"token": p.b.issue()})
	})
}

func TestRunFake(t *testing.T) {
	identitytest.Run(t, func(t *testing.T) identitytest.Env {
		b := &backend{now: time.Unix(1_700_000_000, 0), sessions: map[string]time.Time{}}
		set := func(f func()) { b.mu.Lock(); defer b.mu.Unlock(); f() }
		req := func() *http.Request { return httptest.NewRequest(http.MethodGet, "http://localhost/x", nil) }
		return identitytest.Env{
			Provider: fakeProvider{b},
			Other:    fakeProvider{b},
			NotApplicable: contract.NotApplicable{
				"BrowserGrant": "the fake logs in through its route only",
			},
			Request: req,
			Issue:   func(*testing.T) string { return b.issue() },
			Invalid: map[string]func(*testing.T) *http.Request{
				"bad host": func(*testing.T) *http.Request {
					r := httptest.NewRequest(http.MethodGet, "http://evil.example/x", nil)
					r.Header.Set("Authorization", "Bearer "+b.issue())
					return r
				},
			},
			RouteRequests: func(*testing.T) []*http.Request {
				return []*http.Request{httptest.NewRequest(http.MethodPost, "/auth/login", nil)}
			},
			Expire: func(*testing.T) { set(func() { b.now = b.now.Add(2 * time.Hour) }) },
			Break:  func(*testing.T) { set(func() { b.broken = true }) },
			Stall:  func(*testing.T) { set(func() { b.stall = true }) },
			Logout: func(_ *testing.T, tok string) { set(func() { delete(b.sessions, tok) }) },
			Logs:   func() string { return "" },
		}
	})
}
