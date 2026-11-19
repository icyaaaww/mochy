package data_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/identity/app"
	identitydata "github.com/mochyai/mochy/internal/identity/data"
	"github.com/mochyai/mochy/internal/identity/domain"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest"
)

func newSession(t *testing.T, at time.Time) ([32]byte, domain.Session) {
	t.Helper()
	ref, err := domain.NewSubjectRef("https://idp.example", "sub-"+uniq())
	must(t, "ref", err)
	s, err := domain.NewSession(ref, at)
	must(t, "session", err)
	s.Email, s.EmailVerified = "a@example.com", true
	return sha256.Sum256([]byte(uniq())), s
}

// A session reads back as it was stored; an unknown hash is ErrNotFound.
func testSessionRoundTrip(t *testing.T, db store.DB) {
	ctx := context.Background()
	repo := identitydata.NewSessions(db)
	hash, s := newSession(t, now)
	must(t, "create", repo.Create(ctx, hash, s))
	got, err := repo.Get(ctx, hash)
	if err != nil || got.Ref != s.Ref || got.Email != s.Email || !got.EmailVerified || !got.Created.Equal(now) ||
		!got.Renewed.Equal(now) {
		t.Fatalf("get = %+v, %v; want %+v", got, err, s)
	}
	if _, err := repo.Get(ctx, sha256.Sum256([]byte(uniq()))); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("unknown hash: %v", err)
	}
}

// Renew writes only over a renewal a day old, so of concurrent renewals
// one writes and the rest change nothing (no error either).
func testSessionRenew(t *testing.T, db store.DB) {
	ctx := context.Background()
	repo := identitydata.NewSessions(db)
	hash, s := newSession(t, now)
	must(t, "create", repo.Create(ctx, hash, s))
	must(t, "renew within the day", repo.Renew(ctx, hash, now.Add(time.Hour)))
	if got, _ := repo.Get(ctx, hash); !got.Renewed.Equal(now) {
		t.Fatalf("renewed within the day to %v", got.Renewed)
	}
	at := now.Add(domain.SessionRenewEvery)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Go(func() { errs <- repo.Renew(ctx, hash, at.Add(time.Duration(i)*time.Millisecond)) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		must(t, "concurrent renew", err)
	}
	got, _ := repo.Get(ctx, hash)
	if got.Renewed.Before(at) || got.Renewed.After(at.Add(8*time.Millisecond)) {
		t.Fatalf("renewed to %v; want one of the concurrent times", got.Renewed)
	}
}

// Delete removes the row and publishes RevokedHint with the session's
// id; deleting a missing row publishes nothing and is not an error.
func testSessionDeleteHint(t *testing.T, db store.DB) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	repo := identitydata.NewSessions(db)
	hash, s := newSession(t, now)
	must(t, "create", repo.Create(ctx, hash, s))
	hints := storetest.Subscribe(t, ctx, db, identity.RevokedHint)
	must(t, "delete missing", repo.Delete(ctx, sha256.Sum256([]byte(uniq()))))
	must(t, "delete", repo.Delete(ctx, hash))
	if _, err := repo.Get(ctx, hash); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
	for {
		select {
		case h := <-hints:
			if h.Topic != identity.RevokedHint {
				continue
			}
			if string(h.Payload) != app.SessionID(hash) {
				t.Fatalf("RevokedHint for %q; want %q (a missing row must publish none)", h.Payload, app.SessionID(hash))
			}
			return
		case <-ctx.Done():
			t.Fatal("RevokedHint never arrived")
		}
	}
}

// An operator deleting the row by hand ends the session for every
// process: the next Verify, through the real store, is rejected.
func testSessionAdminDelete(t *testing.T, db store.DB) {
	ctx := context.Background()
	sessions := app.NewSessions(identitydata.NewAccounts(db), identitydata.NewSessions(db), nil, wallclock.Clock{}, nil)
	ref, _ := domain.NewSubjectRef("https://idp.example", "sub-"+uniq())
	repo := identitydata.NewSessions(db)
	tok := uniq()
	hash := sha256.Sum256([]byte(tok))
	s, _ := domain.NewSession(ref, time.Now())
	must(t, "create", repo.Create(ctx, hash, s))
	if _, err := sessions.Verify(ctx, tok); err != nil {
		t.Fatalf("before the delete: %v", err)
	}
	must(t, "delete by hand", db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		_, err := query.Of(tx).Exec(`DELETE FROM identity_sessions WHERE subject = ?`, ref.Subject)
		return err
	}))
	if _, err := sessions.Verify(ctx, tok); !errors.Is(err, identity.ErrRejected) {
		t.Fatalf("after the row was deleted: %v; want ErrRejected", err)
	}
}
