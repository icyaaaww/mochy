package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/identity/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// SessionID is the public name of the session stored under hash, the one
// RevokedHint carries and long-lived connections are matched by: half of
// the token's SHA-256, so neither the token nor the stored key leaks.
func SessionID(hash [32]byte) string { return hex.EncodeToString(hash[:16]) }

// Sessions are the deployment's own sessions (identity.Sessions): every
// interactive provider starts one once it has proved who the subject is,
// and every later request is checked against the row alone.
type Sessions struct {
	accounts Accounts
	store    SessionStore
	profiles *Profiles
	clock    kernel.Clock
	log      *slog.Logger
}

var _ identity.Sessions = (*Sessions)(nil)

// NewSessions returns the session use cases; every argument is required.
func NewSessions(accounts Accounts, store SessionStore, profiles *Profiles, clock kernel.Clock, log *slog.Logger) *Sessions {
	return &Sessions{accounts: accounts, store: store, profiles: profiles, clock: clock, log: log}
}

// Start registers ext's subject on first sight, fills the name and avatar
// the account still lacks from ext.Profile (a failure there only logs: it
// never fails a login), and stores a new session under its token's hash.
func (s *Sessions) Start(ctx context.Context, ext identity.External) (string, time.Time, error) {
	ref, err := domain.NewSubjectRef(ext.Issuer, ext.Subject)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("identity/app: start session: %w: %w", identity.ErrRejected, err)
	}
	acc, ver, err := account(ctx, s.accounts, ref, ext.Profile.DisplayName)
	if err != nil {
		return "", time.Time{}, err
	}
	s.profiles.fill(ctx, acc, ver, ext.Profile)
	now := s.clock.Now()
	sess, err := domain.NewSession(ref, now)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("identity/app: start session: %w: %w", identity.ErrRejected, err)
	}
	sess.Email, sess.EmailVerified = ext.Profile.Email, ext.Profile.EmailVerified
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", time.Time{}, undetermined("session random", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	if err := s.store.Create(ctx, sha256.Sum256([]byte(token)), sess); err != nil {
		return "", time.Time{}, undetermined("create session", err)
	}
	return token, now.Add(domain.SessionMax), nil
}

// Verify checks token against its row. A missing or ended session is
// identity.ErrRejected; a store failure on the read is ErrUndetermined. A
// failed renewal only logs: the session is still live, and the next
// request renews it.
func (s *Sessions) Verify(ctx context.Context, token string) (identity.External, error) {
	hash := sha256.Sum256([]byte(token))
	sess, err := s.store.Get(ctx, hash)
	if errors.Is(err, ErrNotFound) {
		return identity.External{}, fmt.Errorf("identity/app: verify session: %w: %w", identity.ErrRejected, err)
	}
	if err != nil {
		return identity.External{}, undetermined("get session", err)
	}
	now := s.clock.Now()
	if err := sess.Check(now); err != nil {
		return identity.External{}, fmt.Errorf("identity/app: verify session: %w: %w", identity.ErrRejected, err)
	}
	if sess.Renew(now) {
		if err := s.store.Renew(ctx, hash, now); err != nil {
			s.log.WarnContext(ctx, "identity: renew session", "err", err)
		}
	}
	return identity.External{Issuer: string(sess.Ref.Issuer), Subject: sess.Ref.Subject, SessionID: SessionID(hash),
		Profile: identity.ProfileClaims{Email: sess.Email, EmailVerified: sess.EmailVerified}, Expires: sess.ExpiresAt()}, nil
}

// End deletes the session of token; an empty or unknown token is a no-op.
func (s *Sessions) End(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	if err := s.store.Delete(ctx, sha256.Sum256([]byte(token))); err != nil {
		return undetermined("delete session", err)
	}
	return nil
}

// SessionAlive reports whether sessionID (32 lowercase hex digits of the
// session token's SHA-256 prefix) names a live, unexpired session. It is
// strictly read-only and never renews the session's idle TTL.
func (s *Sessions) SessionAlive(ctx context.Context, sessionID string) (bool, error) {
	if len(sessionID) != 32 {
		return false, nil
	}
	raw, err := hex.DecodeString(sessionID)
	if err != nil || len(raw) != 16 {
		return false, nil
	}
	var prefix [16]byte
	copy(prefix[:], raw)
	sess, err := s.store.GetByIDPrefix(ctx, prefix)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, undetermined("session alive", err)
	}
	if err := sess.Check(s.clock.Now()); err != nil {
		return false, nil
	}
	return true, nil
}
