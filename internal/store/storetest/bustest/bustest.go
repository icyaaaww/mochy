// Package bustest is the contract suite of a hintbus.Bus. Every bus runs
// Run: the two built-in ones, and any second implementation, such as the
// degraded bus of this package. The cases hold what the store seam lets a
// reader rely on and nothing more: a Hint may be lost, merged, repeated or
// late, and every loss is made up by a Resync.
package bustest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/hintbus"
	"github.com/mochyai/mochy/internal/testkit/contract"
)

// Env opens buses for the suite.
type Env struct {
	// Open returns a new bus, closed when t ends, on the instance named
	// instance. Two buses on one instance are two processes of it when
	// Shared is set; buses on different instances are isolated from each
	// other. slow asks for a bus that sends to other processes far later
	// than the suite waits, so only Close can send what it queued.
	Open func(t *testing.T, instance string, slow bool) hintbus.Bus
	// Shared: buses Open returns on one instance reach each other. An
	// in-process bus serves one process, so it is not.
	Shared bool
	// Break drops every subscription connection of the instance so the
	// buses reconnect.
	Break func(t *testing.T, instance string)
	// NotApplicable says why the bus lacks Shared or Break, if it does.
	NotApplicable contract.NotApplicable
}

// Wait bounds every wait of the suite: a correct bus delivers, or makes up
// for a loss with a Resync, far sooner.
const Wait = 10 * time.Second

// Run runs the contract on env.
func Run(t *testing.T, env Env) {
	env.NotApplicable.Known(t, "Shared", "Break")
	for _, c := range []struct {
		name string
		fn   func(*testing.T, Env)
	}{
		{"Delivers", delivers},
		{"Topics", topics},
		{"ResyncReachesAll", resyncReachesAll},
		{"OverflowResyncs", overflowResyncs},
		{"CloseEndsSubscriptions", closeEndsSubscriptions},
		{"CloseDrains", closeDrains},
		{"OtherProcess", otherProcess},
		{"Isolated", isolated},
		{"ResyncAfterReconnect", resyncAfterReconnect},
	} {
		t.Run(c.name, func(t *testing.T) { c.fn(t, env) })
	}
}

func uniq(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return prefix + "-" + hex.EncodeToString(b)
}

func subscribe(t *testing.T, b hintbus.Bus, topics ...string) <-chan store.Hint {
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	return b.Subscribe(ctx, topics...)
}

// await receives until a Hint {topic, payload} or a Resync arrives, and
// reports which. Every Hint on the way must be one that was published:
// pub holds them (a nil pub accepts any).
func await(t *testing.T, ch <-chan store.Hint, topic, payload string, pub map[[2]string]bool) (got, resync bool) {
	t.Helper()
	deadline := time.After(Wait)
	for {
		select {
		case h, ok := <-ch:
			if !ok {
				t.Fatalf("subscription closed waiting for %q", topic)
			}
			if h.IsResync() {
				return false, true
			}
			checkKnown(t, h, pub)
			if h.Topic == topic && string(h.Payload) == payload {
				return true, false
			}
		case <-deadline:
			t.Fatalf("neither %q %q nor a Resync within %v", topic, payload, Wait)
		}
	}
}

func checkKnown(t *testing.T, h store.Hint, pub map[[2]string]bool) {
	t.Helper()
	if pub != nil && !pub[[2]string{h.Topic, string(h.Payload)}] {
		t.Fatalf("received %q %q, which was never published", h.Topic, h.Payload)
	}
}

func publish(b hintbus.Bus, pub map[[2]string]bool, topic, payload string) {
	pub[[2]string{topic, payload}] = true
	b.Publish([]store.Hint{{Topic: topic, Payload: []byte(payload)}})
}

// delivers: a published Hint reaches this process's subscriber with its
// payload, or a Resync takes its place.
func delivers(t *testing.T, env Env) {
	b := env.Open(t, "a", false)
	topic := uniq("d")
	ch := subscribe(t, b, topic)
	pub := map[[2]string]bool{}
	publish(b, pub, topic, "p1")
	await(t, ch, topic, "p1", pub)
	publish(b, pub, topic, "")
	await(t, ch, topic, "", pub)
}

// topics: a subscriber gets only its topics, a Resync always; one with no
// topics gets every Hint.
func topics(t *testing.T, env Env) {
	b := env.Open(t, "a", false)
	mine, other := uniq("mine"), uniq("other")
	ch := subscribe(t, b, mine)
	all := subscribe(t, b)
	pub := map[[2]string]bool{}
	publish(b, pub, other, "x")
	publish(b, pub, mine, "m")
	await(t, ch, mine, "m", pub)
	if got, resync := await(t, all, other, "x", pub); !got && !resync {
		t.Fatal("a subscriber of every topic missed a Hint without a Resync")
	}
	drain(ch, func(h store.Hint) {
		if h.Topic == other {
			t.Fatalf("a subscriber of %q got %q", mine, other)
		}
	})
}

// drain takes what ch holds or receives within a short quiet period.
func drain(ch <-chan store.Hint, each func(store.Hint)) {
	for {
		select {
		case h, ok := <-ch:
			if !ok {
				return
			}
			each(h)
		case <-time.After(300 * time.Millisecond):
			return
		}
	}
}

// resyncReachesAll: Resync reaches every subscriber of the bus, whatever
// its topics.
func resyncReachesAll(t *testing.T, env Env) {
	b := env.Open(t, "a", false)
	chs := []<-chan store.Hint{subscribe(t, b, uniq("r")), subscribe(t, b), subscribe(t, b, uniq("r"), uniq("r"))}
	b.Resync()
	for i, ch := range chs {
		if _, resync := await(t, ch, "", "\x00never", map[[2]string]bool{}); !resync {
			t.Fatalf("subscriber %d got no Resync", i)
		}
	}
}
