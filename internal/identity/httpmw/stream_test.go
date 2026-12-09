package httpmw_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/identity/app"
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

// The stream ends at the session's expiry or the handshake bound, whichever
// is first, and not a moment before, with ErrStreamDeadline as cause.
func TestStreamClosedAtDeadline(t *testing.T) {
	for _, c := range []struct {
		name, auth string
		after      time.Duration
	}{
		{"handshake bound", "Bearer good", app.StreamMaxAge},
		{"session expiry", "Bearer short", shortSession},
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
