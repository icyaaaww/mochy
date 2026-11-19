package data_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/identity"
	identitydata "github.com/mochyai/mochy/internal/identity/data"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// A login state is read back once, with what was put; a second Take, an
// unknown state and an expired one are rejected.
func testLoginStateRoundTrip(t *testing.T, db store.DB) {
	ctx := context.Background()
	states := identitydata.NewLoginStates(db)
	in := identity.LoginState{Verifier: "verifier-" + uniq(), ReturnTo: "https://app.example/x", ExpiresAt: now.Add(10 * time.Minute)}
	state := "state-" + uniq()
	must(t, "put", states.Put(ctx, state, in, now))
	got, err := states.Take(ctx, state, now.Add(time.Minute))
	if err != nil || got.Verifier != in.Verifier || got.ReturnTo != in.ReturnTo || !got.ExpiresAt.Equal(in.ExpiresAt) {
		t.Fatalf("take = %+v, %v; want %+v", got, err, in)
	}
	for name, s := range map[string]string{"second take": state, "unknown": "state-" + uniq()} {
		if _, err := states.Take(ctx, s, now); !errors.Is(err, identity.ErrRejected) {
			t.Fatalf("%s: err = %v; want ErrRejected", name, err)
		}
	}
	expired := "state-" + uniq()
	must(t, "put expiring", states.Put(ctx, expired, in, now))
	if _, err := states.Take(ctx, expired, in.ExpiresAt); !errors.Is(err, identity.ErrRejected) {
		t.Fatalf("take at expiry: err = %v; want ErrRejected", err)
	}
}

// The raw state is never stored, only its hash.
func testLoginStateHashed(t *testing.T, db store.DB) {
	ctx := context.Background()
	state := "state-" + uniq()
	must(t, "put", identitydata.NewLoginStates(db).Put(ctx, state, identity.LoginState{Verifier: "v", ExpiresAt: now.Add(time.Minute)}, now))
	var n int
	must(t, "count", db.Read(ctx, func(ctx context.Context, s store.Snapshot) error {
		return query.Of(s).QueryRow(`SELECT COUNT(*) FROM identity_login_states WHERE hash = ?`, []byte(state)).Scan(&n)
	}))
	if n != 0 {
		t.Fatal("the raw state is stored as the key")
	}
}

// Of concurrent Takes of one state exactly one succeeds.
func testLoginStateConcurrentTake(t *testing.T, db store.DB) {
	ctx := context.Background()
	states := identitydata.NewLoginStates(db)
	state := "state-" + uniq()
	must(t, "put", states.Put(ctx, state, identity.LoginState{Verifier: "v", ExpiresAt: now.Add(time.Minute)}, now))
	var ok atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := states.Take(ctx, state, now); err == nil {
				ok.Add(1)
			} else if !errors.Is(err, identity.ErrRejected) {
				t.Errorf("take: %v", err)
			}
		})
	}
	wg.Wait()
	if ok.Load() != 1 {
		t.Fatalf("%d takes succeeded; want 1", ok.Load())
	}
}

// Put drops the states that expired by its now.
func testLoginStatePutPrunes(t *testing.T, db store.DB) {
	ctx := context.Background()
	states := identitydata.NewLoginStates(db)
	old := "state-" + uniq()
	must(t, "put old", states.Put(ctx, old, identity.LoginState{Verifier: "v", ExpiresAt: now.Add(time.Minute)}, now))
	must(t, "put new", states.Put(ctx, "state-"+uniq(), identity.LoginState{Verifier: "v", ExpiresAt: now.Add(time.Hour)}, now.Add(2*time.Minute)))
	var n int
	must(t, "count", db.Read(ctx, func(ctx context.Context, s store.Snapshot) error {
		return query.Of(s).QueryRow(`SELECT COUNT(*) FROM identity_login_states WHERE expires_at <= ?`, now.Add(2*time.Minute)).Scan(&n)
	}))
	if n != 0 {
		t.Fatalf("%d expired states left after Put", n)
	}
}
