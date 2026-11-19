package bustest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
)

// overflow is more Hints than any subscriber buffer holds.
const overflow = 4096

// overflowResyncs: a subscriber that does not read while many Hints are
// published loses some, and then gets a Resync; it still gets later Hints.
func overflowResyncs(t *testing.T, env Env) {
	b := env.Open(t, "a", false)
	topic := uniq("o")
	ch := subscribe(t, b, topic)
	pub := map[[2]string]bool{}
	for i := range overflow {
		publish(b, pub, topic, fmt.Sprint(i))
	}
	time.Sleep(500 * time.Millisecond) // let a late bus deliver what it will
	seen, resync := map[string]bool{}, false
	drain(ch, func(h store.Hint) {
		if h.IsResync() {
			resync = true
			return
		}
		checkKnown(t, h, pub)
		seen[string(h.Payload)] = true
	})
	if len(seen) < overflow && !resync {
		t.Fatalf("%d of %d Hints arrived and no Resync", len(seen), overflow)
	}
	publish(b, pub, topic, "after")
	await(t, ch, topic, "after", pub)
}

// closeEndsSubscriptions: a subscription's channel closes when its ctx
// ends and when the bus closes; one taken after Close is closed at once.
func closeEndsSubscriptions(t *testing.T, env Env) {
	b := env.Open(t, "a", false)
	ctx, cancel := context.WithCancel(t.Context())
	byCtx := b.Subscribe(ctx, uniq("c"))
	cancel()
	waitClosed(t, byCtx, "after its ctx ended")
	byClose := subscribe(t, b, uniq("c"))
	if err := b.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waitClosed(t, byClose, "after Close")
	waitClosed(t, subscribe(t, b, uniq("c")), "taken after Close")
	if err := b.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func waitClosed(t *testing.T, ch <-chan store.Hint, what string) {
	t.Helper()
	deadline := time.After(Wait)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatalf("subscription not closed %s", what)
		}
	}
}

// closeDrains: Close sends what the bus still queued for other processes
// (a Retire's Hint must not wait for a peer's renewal), on a bus that
// would otherwise send it long after the suite stops waiting.
func closeDrains(t *testing.T, env Env) {
	env.NotApplicable.Need(t, "Shared", env.Shared)
	slow, peer := env.Open(t, "a", true), env.Open(t, "a", false)
	topic := uniq("cd")
	ch := subscribe(t, peer, topic)
	pub := map[[2]string]bool{}
	warm := uniq("warm")
	publish(slow, pub, warm, "") // the sender has just sent and now sleeps
	time.Sleep(200 * time.Millisecond)
	publish(slow, pub, topic, "last")
	if err := slow.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	await(t, ch, topic, "last", pub)
}

// otherProcess: another process's subscriber on the same instance gets
// the Hint, or a Resync in its place.
func otherProcess(t *testing.T, env Env) {
	env.NotApplicable.Need(t, "Shared", env.Shared)
	a1, a2 := env.Open(t, "a", false), env.Open(t, "a", false)
	topic := uniq("op")
	ch := subscribe(t, a2, topic)
	pub := map[[2]string]bool{}
	publish(a1, pub, topic, "x")
	await(t, ch, topic, "x", pub)
}

// isolated: a Hint published on one instance never reaches a subscriber of
// another. The other instance's own marker, published after the first
// instance delivered, bounds the wait.
func isolated(t *testing.T, env Env) {
	a, b := env.Open(t, "a", false), env.Open(t, "b", false)
	leak, marker := uniq("leak"), uniq("marker")
	onA, onB := subscribe(t, a, leak), subscribe(t, b, leak, marker)
	pa, pb := map[[2]string]bool{}, map[[2]string]bool{}
	publish(a, pa, leak, "x")
	await(t, onA, leak, "x", pa)
	if env.NotApplicable.Has(t, "Shared", env.Shared) {
		a2 := env.Open(t, "a", false)
		onA2 := subscribe(t, a2, marker)
		publish(a, pa, marker, "a")
		await(t, onA2, marker, "a", pa) // a's sends have gone out
	}
	publish(b, pb, marker, "b")
	await(t, onB, marker, "b", pb) // checkKnown fails on a's Hint
}

// resyncAfterReconnect: after the subscription connection is lost, every
// subscriber gets a Resync, and later Hints still arrive.
func resyncAfterReconnect(t *testing.T, env Env) {
	env.NotApplicable.Need(t, "Break", env.Break != nil)
	b := env.Open(t, "a", false)
	topic := uniq("rc")
	ch, all := subscribe(t, b, topic), subscribe(t, b)
	env.Break(t, "a")
	for i, c := range []<-chan store.Hint{ch, all} {
		if _, resync := await(t, c, "", "\x00never", nil); !resync {
			t.Fatalf("subscriber %d got no Resync after the reconnect", i)
		}
	}
	pub := map[[2]string]bool{}
	publish(b, pub, topic, "later")
	for {
		if got, _ := await(t, ch, topic, "later", pub); got {
			return
		}
		// A Resync may come first (the reconnect's, or a lost Hint's);
		// publish again so the wait is about delivery, not timing.
		publish(b, pub, topic, "later")
	}
}
