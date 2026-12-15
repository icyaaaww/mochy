package redisbus

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/alicebob/miniredis/v2/server"
	"github.com/redis/go-redis/v9"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/hintbus"
	"github.com/mochyai/mochy/internal/store/storetest/bustest"
)

// slowFlush makes the sender wait far longer than the suite does.
const slowFlush = time.Hour

// env opens buses on the Redis at addr. Every test gets its own instance
// IDs, so tests never share a channel; buses on one ID are processes of
// one instance. A bus is built by New's constructor, as a store provider
// calls it; only
// the slow one is started with its long flush.
func env(addr string, brk func(t *testing.T)) bustest.Env {
	opt := &redis.Options{Addr: addr}
	return bustest.Env{
		Shared: true,
		Open: func(t *testing.T, instance string, slow bool) hintbus.Bus {
			id := t.Name() + "/" + instance
			var b hintbus.Bus
			var err error
			if slow {
				b, err = start(t.Context(), opt, channel(id), slowFlush)
			} else {
				b, err = newWith(opt)(t.Context(), hintbus.Instance{ID: id})
			}
			if err != nil {
				t.Fatalf("open bus: %v", err)
			}
			t.Cleanup(func() {
				if err := b.Close(); err != nil {
					t.Errorf("Close: %v", err)
				}
			})
			return b
		},
		Break: func(t *testing.T, _ string) { brk(t) },
	}
}

// TestBusContract: the bus keeps the contract on an in-process Redis.
// Break closes the server, which drops every connection, and starts it
// again on the same port: what was sent in between is gone.
func TestBusContract(t *testing.T) {
	m := miniredis.RunT(t)
	bustest.Run(t, env(m.Addr(), func(t *testing.T) {
		m.Close()
		if err := m.Restart(); err != nil {
			t.Fatalf("restart miniredis: %v", err)
		}
	}))
}

// TestDegradedBusContract: the degraded bus over it keeps it too.
func TestDegradedBusContract(t *testing.T) {
	m := miniredis.RunT(t)
	bustest.Run(t, bustest.Degrade(t, env(m.Addr(), func(t *testing.T) {
		m.Close()
		if err := m.Restart(); err != nil {
			t.Fatalf("restart miniredis: %v", err)
		}
	})))
}

// TestOpenFails: a constructor that cannot reach Redis returns an error
// instead of a bus that never delivers.
func TestOpenFails(t *testing.T) {
	m := miniredis.RunT(t)
	addr := m.Addr()
	m.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	b, err := newWith(&redis.Options{Addr: addr, MaxRetries: -1})(ctx, hintbus.Instance{ID: "gone"})
	if err == nil {
		_ = b.Close()
		t.Fatal("New on a closed server returned a bus")
	}
}

// TestNewURL: New takes go-redis's URL form; a URL that does not parse is
// refused before any connection and its error does not repeat the
// password, and a parsed one opens a bus that delivers.
func TestNewURL(t *testing.T) {
	for _, u := range []string{"http://h:6379", "redis://:s3cret@h:6379/x", "redis://:s3cret@h:6379/0?dial_timeout=x", ":"} {
		if _, err := New(u); err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("New(%q) = %v, want an error without the password", u, err)
		}
	}
	m := miniredis.RunT(t)
	newBus, err := New("redis://" + m.Addr() + "/0")
	if err != nil {
		t.Fatal(err)
	}
	b, err := newBus(t.Context(), hintbus.Instance{ID: t.Name()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := b.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()
	ch := b.Subscribe(t.Context(), "t")
	b.Publish([]store.Hint{{Topic: "t", Payload: []byte("p")}})
	select {
	case h := <-ch:
		if h.Topic != "t" || string(h.Payload) != "p" {
			t.Fatalf("got %+v", h)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no Hint through the bus New built")
	}
}

// TestResubscribeRefused: a server that answers the resubscription after
// a reconnect with an error (a restarting Redis's LOADING) leaves the
// connection subscribed to nothing; the bus subscribes again until Redis
// confirms, then Resyncs, and Hints arrive again.
func TestResubscribeRefused(t *testing.T) {
	m := miniredis.RunT(t)
	b, err := newWith(&redis.Options{Addr: m.Addr()})(t.Context(), hintbus.Instance{ID: t.Name()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := b.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()
	ch := b.Subscribe(t.Context(), "t")
	m.Close()
	// Keep the server unavailable until the SUBSCRIBE hook is installed.
	const loading = "LOADING Redis is loading the dataset in memory"
	m.SetError(loading)
	if err := m.Restart(); err != nil {
		t.Fatal(err)
	}
	refused := make(chan struct{})
	srv := m.Server()
	srv.SetPreHook(func(c *server.Peer, cmd string, _ ...string) bool {
		if cmd != "SUBSCRIBE" {
			return false
		}
		c.WriteError(loading)
		srv.SetPreHook(nil)
		close(refused)
		return true
	})
	deadline := time.After(10 * time.Second)
	select {
	case <-refused:
	case <-deadline:
		t.Fatal("no SUBSCRIBE reached the restarting server")
	}
	select {
	case h := <-ch:
		if !h.IsResync() {
			t.Fatalf("after resubscription: got %+v, want Resync", h)
		}
	case <-deadline:
		t.Fatal("no Resync after the refused resubscription")
	}
	b.Publish([]store.Hint{{Topic: "t", Payload: []byte("p")}})
	select {
	case h := <-ch:
		if h.Topic != "t" || string(h.Payload) != "p" {
			t.Fatalf("after recovery: got %+v, want t/p", h)
		}
	case <-deadline:
		t.Fatal("no Hint after the refused resubscription")
	}
}
