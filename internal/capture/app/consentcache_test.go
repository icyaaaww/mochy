package app

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mochyai/mochy/internal/capture/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// openScope waits for the first load, as a call does before it decides,
// then reports the switch.
func openScope(ctx context.Context, c *ConsentCache, owner kernel.OwnerID) bool {
	c.Await(ctx, owner)
	return optedIn(c, owner)
}

// optedIn is the cached switch, read without waiting as capture reads it.
func optedIn(c *ConsentCache, owner kernel.OwnerID) bool {
	on, _ := c.State(owner)
	return on
}

func TestConsentFollowsPublishedChangesWithoutPolling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, bus := newSwitches(), newHub()
		consent := newConsentCache(store, bus, clock, 10*time.Minute, time.Minute)
		runCache(t, consent)
		if openScope(t.Context(), consent, "alice") {
			t.Fatal("an owner without a ledger must start off")
		}
		store.set("alice", true)
		// Another instance saved the switch and published a hint.
		bus.publish("alice")
		synctest.Wait()
		if !optedIn(consent, "alice") {
			t.Fatal("published change not applied")
		}
		if got := store.readCount("alice"); got != 2 {
			t.Fatalf("reads = %d, want initial load + one reload", got)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if got := store.readCount("alice"); got != 2 {
			t.Fatalf("consent polled storage without a change: %d reads", got)
		}
	})
}

// One subscription serves every cached owner; a resync (a reconnect, when
// hints may have been lost) reloads them all; the end of Run ends it.
func TestConsentSharesOneSubscriptionAcrossCachedUsers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, bus := newSwitches(), newHub()
		consent := NewConsentCache(store, bus, clock)
		stop := runCache(t, consent)
		for i := range 40 {
			openScope(t.Context(), consent, kernel.OwnerID(fmt.Sprintf("user-%d", i)))
		}
		synctest.Wait()
		if bus.subscribers() != 1 || bus.subscribes != 1 {
			t.Fatalf("%d subscriptions, want one shared", bus.subscribes)
		}
		store.set("user-0", true)
		store.set("user-39", true)
		bus.publish("") // the resync after a reconnect
		synctest.Wait()
		if !optedIn(consent, "user-0") || !optedIn(consent, "user-39") {
			t.Fatal("resync did not reload all cached owners")
		}
		stop()
		synctest.Wait()
		if bus.subscribers() != 0 {
			t.Fatal("the end of Run left the shared subscription running")
		}
		// An owner cached before the end is looked up as closed: no wait.
		consent.Await(t.Context(), "user-0")
		if _, known := consent.State("user-0"); known {
			t.Fatal("a stopped cache still answers from a cached entry")
		}
	})
}

// A change whose hint was lost with the connection is picked up by the
// resync that follows the reconnect.
func TestConsentReloadsAfterResync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, bus := newSwitches(), newHub()
		consent := newConsentCache(store, bus, clock, 10*time.Minute, time.Minute)
		runCache(t, consent)
		openScope(t.Context(), consent, "alice")
		store.set("alice", true)
		bus.publish("")
		synctest.Wait()
		if !optedIn(consent, "alice") {
			t.Fatal("change missed during the disconnect was not reloaded")
		}
	})
}

// An owner in use (capture looks it up on every call) stays cached; one
// idle for the TTL is evicted, and the next lookup reloads it as unknown,
// which capture does not prune (the ledger decides).
func TestConsentEvictsIdleUsersButKeepsUsedOnes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, bus := newSwitches(), newHub()
		store.set("alice", true)
		store.set("bob", true)
		consent := newConsentCache(store, bus, clock, 10*time.Minute, time.Minute)
		runCache(t, consent)
		if !openScope(t.Context(), consent, "alice") || !openScope(t.Context(), consent, "bob") {
			t.Fatal("both opted in")
		}
		for range 3 { // alice's run keeps calling; bob is idle
			time.Sleep(5 * time.Minute)
			consent.State("alice")
		}
		synctest.Wait()
		consent.mu.Lock()
		_, bobCached := consent.owners["bob"]
		consent.mu.Unlock()
		if bobCached {
			t.Fatal("idle owner was not evicted")
		}
		if bus.subscribers() != 1 || !optedIn(consent, "alice") {
			t.Fatal("owner in use was evicted")
		}
		store.set("bob", false)
		if consent.Refused("bob") {
			t.Fatal("a cold reload is unknown, not refused")
		}
		synctest.Wait()
		if !consent.Refused("bob") || store.readCount("bob") != 2 {
			t.Fatalf("evicted owner not reloaded: reads=%d", store.readCount("bob"))
		}
	})
}

// blockingRepo answers once release is closed.
type blockingRepo struct {
	ConsentRepo
	release chan struct{}
}

func (b blockingRepo) Get(ctx context.Context, o kernel.OwnerID) (domain.ConsentLedger, Version, error) {
	select {
	case <-b.release:
		l := domain.NewConsentLedger(o)
		l.OptIn(time.Now())
		return l, 1, nil
	case <-ctx.Done():
		return domain.ConsentLedger{}, 0, ctx.Err()
	}
}

func TestConsentColdMissDoesNotBlockCapture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		consent := newConsentCache(blockingRepo{release: release}, newHub(), clock, 10*time.Minute, time.Minute)
		runCache(t, consent)
		start := time.Now()
		if on, known := consent.State("alice"); on || known || time.Since(start) != 0 {
			t.Fatal("cold miss must report off without waiting for storage")
		}
		close(release)
		synctest.Wait()
		if !optedIn(consent, "alice") {
			t.Fatal("background load did not land")
		}
	})
}

func TestConsentReadFailureKeepsLastConfirmedValue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, bus := newSwitches(), newHub()
		store.set("alice", true)
		consent := newConsentCache(store, bus, clock, 10*time.Minute, time.Minute)
		runCache(t, consent)
		if !openScope(t.Context(), consent, "alice") {
			t.Fatal("alice opted in")
		}
		store.fail(errors.New("deadline exceeded"))
		bus.publish("alice")
		time.Sleep(time.Minute) // retries back off while the store is down
		synctest.Wait()
		if !optedIn(consent, "alice") {
			t.Fatal("storage outage flipped consent")
		}
		if n := store.readCount("alice"); n < 3 {
			t.Fatalf("failed reload not retried: %d reads", n)
		}
	})
}

// A reload whose read failed needs no second hint: the switch the hint
// announced is applied by the retry once the store answers again, and the
// retrying stops there.
func TestConsentReloadAfterFailedReadNeedsNoSecondHint(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, bus := newSwitches(), newHub()
		consent := newConsentCache(store, bus, clock, 10*time.Minute, time.Minute)
		runCache(t, consent)
		if openScope(t.Context(), consent, "alice") {
			t.Fatal("an owner without a ledger must start off")
		}
		store.set("alice", true)
		store.fail(errors.New("deadline exceeded"))
		bus.publish("alice")
		synctest.Wait()
		if optedIn(consent, "alice") {
			t.Fatal("the switch was applied by a read that failed")
		}
		store.fail(nil)
		<-time.After(consentBackoffMax)
		synctest.Wait()
		if !optedIn(consent, "alice") {
			t.Fatal("the failed reload was not retried")
		}
		if n := store.readCount("alice"); n != 3 {
			t.Fatalf("reads = %d, want initial load + the failed reload + its retry", n)
		}
		<-time.After(time.Hour)
		synctest.Wait()
		if n := store.readCount("alice"); n != 3 {
			t.Fatalf("a reload that succeeded kept reading: %d reads", n)
		}
	})
}
