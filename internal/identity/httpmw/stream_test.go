package httpmw_test

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/identity/httpmw"
	"github.com/mochyai/mochy/internal/store"
)

// A stream handshake authenticates like a REST request (a browser's
// same-origin SSE and WS carry the session cookie); a query parameter is
// never a credential.
func TestStreamMiddleware(t *testing.T) {
	e := newEnv(t)
	h := httpmw.StreamMiddleware(provider{}, e.svc)(echo)
	for _, c := range []struct {
		name, target, auth string
		code               int
	}{
		{"no credential", "/events", "", http.StatusUnauthorized},
		{"credential in the query", "/events?ticket=good&token=good", "", http.StatusUnauthorized},
		{"bad credential", "/events", "Bearer nope", http.StatusUnauthorized},
		{"provider undetermined", "/events", "Bearer down", http.StatusServiceUnavailable},
		{"valid", "/events", "Bearer good", http.StatusOK},
		{"local no session no expiry", "/events", "Bearer local", http.StatusOK},
	} {
		if w := serve(h, http.MethodGet, c.target, c.auth); w.Code != c.code {
			t.Fatalf("%s: %d; want %d", c.name, w.Code, c.code)
		}
	}
}

// open starts a stream request whose handler blocks until its ctx ends and
// returns a channel closed once the handler returns, along with a pointer to
// context.Cause(r.Context()) (safe to read after the channel closes). It runs
// in a synctest bubble: it returns once the handler is running and the
// request is waiting on its watcher.
func open(t *testing.T, e env, target, auth string) (<-chan struct{}, *error) {
	t.Helper()
	ended := make(chan struct{})
	var cause error
	h := httpmw.StreamMiddleware(provider{}, e.svc)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		cause = context.Cause(r.Context())
	}))
	go func() {
		defer close(ended)
		serve(h, http.MethodGet, target, auth)
	}()
	synctest.Wait()
	return ended, &cause
}

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// The stream ends at the session's expiry (not capped at 15m), and not a
// moment before, with ErrStreamDeadline as cause.
func TestStreamClosedAtDeadline(t *testing.T) {
	for _, c := range []struct {
		name, auth string
		after      time.Duration
	}{
		{"long session expiry", "Bearer good", time.Hour},
		{"short session expiry", "Bearer short", shortSession},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t)
				ended, cause := open(t, e, "/events", c.auth)
				e.clock.AdvanceTo(start.Add(c.after - time.Nanosecond))
				synctest.Wait()
				if isClosed(ended) {
					t.Fatal("stream closed before its deadline")
				}
				e.clock.AdvanceTo(start.Add(c.after))
				synctest.Wait()
				if !isClosed(ended) {
					t.Fatal("stream still open at its deadline")
				}
				if !errors.Is(*cause, identity.ErrStreamDeadline) {
					t.Fatalf("cause = %v, want ErrStreamDeadline", *cause)
				}
			})
		})
	}
}

type racingProvider struct {
	calls     atomic.Int32
	secondErr error
}

func (p *racingProvider) ID() string           { return "racing" }
func (p *racingProvider) Routes() http.Handler { return nil }
func (p *racingProvider) Authenticate(_ context.Context, _ *http.Request) (identity.External, error) {
	if p.calls.Add(1) == 1 {
		return identity.External{
			Issuer:    "single",
			Subject:   "owner",
			SessionID: "sess-race",
			Profile:   identity.ProfileClaims{DisplayName: "Ann"},
			Expires:   start.Add(time.Hour),
		}, nil
	}
	return identity.External{}, p.secondErr
}

// A session revoked in the window between initial Authenticate and
// WatchSession registration is caught by the post-register re-check and
// rejected before the stream handler runs.
func TestStreamReverifiesAfterWatchRegistration(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		wantCode int
	}{
		{"revoked in race window", identity.ErrRejected, http.StatusUnauthorized},
		{"store down in race window", identity.ErrUndetermined, http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			p := &racingProvider{secondErr: tc.err}
			var ran atomic.Bool
			h := httpmw.StreamMiddleware(p, e.svc)(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
				ran.Store(true)
			}))
			w := serve(h, http.MethodGet, "/events", "Bearer good")
			if w.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d", w.Code, tc.wantCode)
			}
			if ran.Load() {
				t.Fatal("stream handler ran despite post-register check failing")
			}
			if p.calls.Load() != 2 {
				t.Fatalf("Authenticate calls = %d, want 2", p.calls.Load())
			}
		})
	}
}

// Logout (or an operator deleting the row) publishes RevokedHint with the
// session's id; the open stream of that session ends with ErrStreamDeadline,
// another one stays.
func TestStreamClosedOnRevocation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t)
		ended, cause := open(t, e, "/events", "Bearer good")
		e.feed.in <- store.Hint{Topic: identity.RevokedHint, Payload: []byte("sess-other")}
		synctest.Wait()
		if isClosed(ended) {
			t.Fatal("another session's revocation ended the stream")
		}
		e.feed.in <- store.Hint{Topic: identity.RevokedHint, Payload: []byte("sess-1")}
		synctest.Wait()
		if !isClosed(ended) {
			t.Fatal("stream still open after its session was revoked")
		}
		if !errors.Is(*cause, identity.ErrStreamDeadline) {
			t.Fatalf("cause = %v, want ErrStreamDeadline", *cause)
		}
	})
}
