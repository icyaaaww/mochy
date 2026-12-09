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

// Live returns only non-expired existing sessions across both SQLite and PG,
// handling extreme byte prefixes (0x00.., 0xff..), duplicates, invalid IDs,
// and batches spanning > 64 sessions.
func testSessionLive(t *testing.T, db store.DB) {
	ctx := context.Background()
	repo := identitydata.NewSessions(db)
	ref, err := domain.NewSubjectRef("https://idp.example", "live-"+uniq())
	must(t, "ref", err)

	// Extreme 16-byte prefixes (all-0x00 and all-0xff) with unique trailing
	// bytes so prefix-range boundary math is exercised without colliding across
	// runs on a shared database.
	var lowHash, highHash [32]byte
	for i := range 16 {
		highHash[i] = 0xff
	}
	lowSalt := sha256.Sum256([]byte("low-" + uniq()))
	highSalt := sha256.Sum256([]byte("high-" + uniq()))
	copy(lowHash[16:], lowSalt[:16])
	copy(highHash[16:], highSalt[:16])
	sLive, _ := domain.NewSession(ref, now)
	must(t, "create low", repo.Create(ctx, lowHash, sLive))
	must(t, "create high", repo.Create(ctx, highHash, sLive))

	// Expired idle and expired max sessions still sitting in the table must not
	// be reported live at checkAt (2 minutes after creation).
	checkAt := now.Add(2 * time.Minute)
	idleHash, sIdle := newSession(t, now.Add(-domain.SessionIdle+time.Minute))
	must(t, "create idle", repo.Create(ctx, idleHash, sIdle))
	maxHash, sMax := newSession(t, now.Add(-domain.SessionMax+time.Minute))
	sMax.Renewed = now // renewed recently, but crosses absolute SessionMax at checkAt
	must(t, "create max", repo.Create(ctx, maxHash, sMax))

	// Deleted session must not be reported live.
	delHash, sDel := newSession(t, now)
	must(t, "create del", repo.Create(ctx, delHash, sDel))
	must(t, "delete del", repo.Delete(ctx, delHash))

	// 70 additional live sessions to cross the 64-ID batch boundary.
	ids := []string{
		app.SessionID(lowHash),
		app.SessionID(lowHash), // duplicate
		app.SessionID(highHash),
		app.SessionID(idleHash),
		app.SessionID(maxHash),
		app.SessionID(delHash),
		"not-hex",
		"",
	}
	wantLive := map[string]bool{
		app.SessionID(lowHash):  true,
		app.SessionID(highHash): true,
	}
	for range 70 {
		h, s := newSession(t, now)
		must(t, "create batch", repo.Create(ctx, h, s))
		id := app.SessionID(h)
		ids = append(ids, id)
		wantLive[id] = true
	}

	// Confirm the expired rows are still physically present in identity_sessions
	// before calling Live, so the test proves Live's SQL filters them out.
	if _, err := repo.Get(ctx, idleHash); err != nil {
		t.Fatalf("idle row was pruned prematurely: %v", err)
	}
	if _, err := repo.Get(ctx, maxHash); err != nil {
		t.Fatalf("max row was pruned prematurely: %v", err)
	}

	got, err := repo.Live(ctx, ids, checkAt)
	must(t, "Live", err)
	if len(got) != len(wantLive) {
		t.Fatalf("Live count = %d, want %d", len(got), len(wantLive))
	}
	for id := range wantLive {
		if !got[id] {
			t.Fatalf("Live missing expected session %s", id)
		}
	}
	for _, dead := range []string{app.SessionID(idleHash), app.SessionID(maxHash), app.SessionID(delHash), "not-hex", ""} {
		if got[dead] {
			t.Fatalf("Live unexpectedly included dead/invalid session %q", dead)
		}
	}
}
