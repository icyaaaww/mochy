package app

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/store"
)

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// waitClosed fails unless ch is closed once every goroutine of the bubble
// is blocked: nothing is left that could still close it.
func waitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	synctest.Wait()
	if !closed(ch) {
		t.Fatalf("%s: not closed", what)
	}
}

// startRevocations runs WatchRevocations until the test ends.
func startRevocations(t *testing.T, e env) {
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { e.svc.WatchRevocations(ctx); close(stopped) }()
	if got := <-e.feed.topics; len(got) != 1 || got[0] != identity.RevokedHint {
		t.Fatalf("subscribed to %v", got)
	}
	t.Cleanup(func() { cancel(); <-stopped })
}

func TestWatchSessionRevocation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv()
		startRevocations(t, e)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel() // the connections nobody revokes end with the test
		far := e.clock.Now().Add(24 * time.Hour)
		a1 := e.svc.WatchSession(ctx, "s1", far)
		a2 := e.svc.WatchSession(ctx, "s1", far)
		b := e.svc.WatchSession(ctx, "s2", far)
		none := e.svc.WatchSession(ctx, "", far)
		probe := e.svc.WatchSession(ctx, "probe", far)

		e.feed.in <- store.Hint{Topic: store.ResyncTopic}
		e.feed.in <- store.Hint{Topic: identity.RevokedHint, Payload: []byte("s1")}
		waitClosed(t, a1, "first s1 connection")
		waitClosed(t, a2, "second s1 connection")

		e.feed.in <- store.Hint{Topic: identity.RevokedHint, Payload: []byte("s1")} // repeated Hint is harmless
		e.feed.in <- store.Hint{Topic: identity.RevokedHint, Payload: []byte("")}
		e.feed.in <- store.Hint{Topic: identity.RevokedHint, Payload: []byte("probe")}
		waitClosed(t, probe, "probe")
		if closed(b) || closed(none) {
			t.Fatalf("unrelated connections closed: s2 %v, no-session %v", closed(b), closed(none))
		}
	})
}

func TestWatchSessionDeadline(t *testing.T) {
	cases := []struct {
		name    string
		expires time.Duration // from now; 0 means no session expiry
		want    time.Duration
	}{
		{"session expiry first", 10 * time.Minute, 10 * time.Minute},
		{"handshake bound first", time.Hour, 15 * time.Minute},
		{"far session expiry", 30 * 24 * time.Hour, 15 * time.Minute},
		{"no session expiry", 0, 15 * time.Minute},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv()
				now := e.clock.Now()
				var exp time.Time
				if c.expires > 0 {
					exp = now.Add(c.expires)
				}
				done := e.svc.WatchSession(context.Background(), "s1", exp)
				synctest.Wait() // the watcher is waiting on its timer
				deadline, ok := e.clock.NextDeadline()
				if !ok || !deadline.Equal(now.Add(c.want)) {
					t.Fatalf("deadline %v (armed %v), want now+%v", deadline.Sub(now), ok, c.want)
				}
				e.clock.AdvanceTo(deadline.Add(-time.Nanosecond))
				synctest.Wait()
				if closed(done) {
					t.Fatal("closed before deadline")
				}
				e.clock.AdvanceTo(deadline)
				waitClosed(t, done, "at deadline")
			})
		})
	}
}

func TestWatchSessionAlreadyExpired(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv()
		done := e.svc.WatchSession(context.Background(), "s1", e.clock.Now())
		waitClosed(t, done, "expired session")
	})
}

// A connection that ended on its own leaves no trace a later revocation
// trips over: revoking its session afterwards neither blocks nor panics,
// and another connection of the same session is still revoked.
func TestWatchSessionCtxEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv()
		startRevocations(t, e)
		ctx, cancel := context.WithCancel(context.Background())
		gone := e.svc.WatchSession(ctx, "s1", time.Time{})
		stays := e.svc.WatchSession(context.Background(), "s1", time.Time{})
		cancel()
		waitClosed(t, gone, "cancelled ctx")
		if closed(stays) {
			t.Fatal("ending one connection ended the other")
		}
		e.feed.in <- store.Hint{Topic: identity.RevokedHint, Payload: []byte("s1")}
		waitClosed(t, stays, "revoked after the first connection ended")
		e.feed.in <- store.Hint{Topic: identity.RevokedHint, Payload: []byte("s1")}
		synctest.Wait()
	})
}
