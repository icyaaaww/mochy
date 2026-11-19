package data_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/identity/app"
	identitydata "github.com/mochyai/mochy/internal/identity/data"
	"github.com/mochyai/mochy/internal/identity/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// barrier releases its waiters once n of them have arrived.
type barrier struct {
	left atomic.Int64
	open chan struct{}
}

func newBarrier(n int) *barrier {
	b := &barrier{open: make(chan struct{})}
	b.left.Store(int64(n))
	return b
}

func (b *barrier) wait(ctx context.Context) error {
	if b.left.Add(-1) == 0 {
		close(b.open)
	}
	select {
	case <-b.open:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// racingAccounts makes n first logins of one subject really collide on the
// real store: each of the first n lookups answers (not found) only once all
// n have, so every caller goes on to Create; and no Save runs until every
// caller has reached it, so every one that lost the Create reads the
// winner's account before the winner's profile save lands.
type racingAccounts struct {
	app.Accounts
	n     int64
	calls atomic.Int64
	read  *barrier
	save  *barrier
}

func newRacingAccounts(inner app.Accounts, n int) *racingAccounts {
	return &racingAccounts{Accounts: inner, n: int64(n), read: newBarrier(n), save: newBarrier(n)}
}

func (r *racingAccounts) GetBySubject(ctx context.Context, ref domain.SubjectRef) (domain.Account, uint64, error) {
	acc, ver, err := r.Accounts.GetBySubject(ctx, ref)
	if r.calls.Add(1) <= r.n {
		if werr := r.read.wait(ctx); werr != nil {
			return domain.Account{}, 0, werr
		}
	}
	return acc, ver, err
}

func (r *racingAccounts) Save(ctx context.Context, acc domain.Account, expected uint64, ev domain.ProfileChanged) error {
	if err := r.save.wait(ctx); err != nil {
		return err
	}
	return r.Accounts.Save(ctx, acc, expected, ev)
}

// memAvatars is the avatar file store: it keeps what was put and not deleted.
type memAvatars struct {
	mu      sync.Mutex
	n       int
	puts    int
	deletes int
	live    map[domain.FileKey]kernel.OwnerID
}

var _ app.AvatarFiles = (*memAvatars)(nil)

func (m *memAvatars) Put(_ context.Context, owner kernel.OwnerID, _ string, _ []byte) (domain.FileKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.n++
	m.puts++
	k := domain.FileKey(fmt.Sprintf("%savatar-%d", domain.AvatarPrefix, m.n))
	if m.live == nil {
		m.live = make(map[domain.FileKey]kernel.OwnerID)
	}
	m.live[k] = owner
	return k, nil
}

func (m *memAvatars) Open(context.Context, kernel.OwnerID, domain.FileKey) (io.ReadCloser, string, error) {
	return nil, "", app.ErrNotFound
}

func (m *memAvatars) Delete(_ context.Context, _ kernel.OwnerID, key domain.FileKey) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deletes++
	delete(m.live, key)
	return nil
}

func count(t *testing.T, db store.DB, stmt string, args ...any) int {
	t.Helper()
	var n int
	must(t, "count", db.Read(t.Context(), func(_ context.Context, rh store.Snapshot) error {
		return query.Of(rh).QueryRow(stmt, args...).Scan(&n)
	}))
	return n
}

// Sixteen first logins of one subject at once leave one Account under one
// Owner, sixteen sessions and exactly one avatar file: every login that
// lost the Create and then lost the profile save to the winner's deletes
// the file it had put.
func testFirstLoginRace(t *testing.T, db store.DB) {
	const n = 16
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	accounts := newRacingAccounts(identitydata.NewAccounts(db), n)
	avatars := &memAvatars{}
	log := slog.New(slog.DiscardHandler)
	sessions := app.NewSessions(accounts, identitydata.NewSessions(db),
		app.NewProfiles(accounts, avatars, log), wallclock.Clock{}, log)
	ext := identity.External{Issuer: "https://idp.example", Subject: "sub-" + uniq(), Profile: identity.ProfileClaims{
		DisplayName: "Ann", Email: "ann@example.com", EmailVerified: true,
		Picture: &identity.Picture{ContentType: "image/png", Data: []byte("\x89PNG\r\n\x1a\nimage")}}}

	tokens := make(chan string, n)
	errs := make(chan error, n)
	for range n {
		go func() {
			tok, _, err := sessions.Start(ctx, ext)
			tokens <- tok
			errs <- err
		}()
	}
	seen := make(map[string]bool)
	for range n {
		must(t, "start", <-errs)
		seen[<-tokens] = true
	}
	if len(seen) != n || seen[""] {
		t.Fatalf("%d distinct tokens from %d logins", len(seen), n)
	}

	ref, err := domain.NewSubjectRef(ext.Issuer, ext.Subject)
	must(t, "ref", err)
	if got := count(t, db, `SELECT COUNT(*) FROM identity_accounts WHERE issuer = ? AND subject = ?`, ref.Issuer, ref.Subject); got != 1 {
		t.Fatalf("%d accounts for one subject; want 1", got)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM identity_sessions WHERE issuer = ? AND subject = ?`, ref.Issuer, ref.Subject); got != n {
		t.Fatalf("%d session rows; want %d", got, n)
	}
	acc, _, err := identitydata.NewAccounts(db).GetBySubject(ctx, ref)
	must(t, "account", err)
	if acc.DisplayName() != "Ann" || acc.Avatar().Kind != domain.AvatarFile {
		t.Fatalf("account %+v; want the login's name and a file avatar", acc.Snapshot())
	}
	avatars.mu.Lock()
	defer avatars.mu.Unlock()
	if avatars.puts != n || avatars.deletes != n-1 {
		t.Fatalf("%d puts, %d deletes; every login puts a file and all but the saved one delete theirs", avatars.puts, avatars.deletes)
	}
	if len(avatars.live) != 1 || avatars.live[acc.Avatar().Key] != acc.Owner() {
		t.Fatalf("live avatar files %v; want only %s of owner %s", avatars.live, acc.Avatar().Key, acc.Owner())
	}
}
