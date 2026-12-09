package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/identity/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// Config is the Service's dependency list.
type Config struct {
	Accounts Accounts
	// Sessions checks session liveness when the revocation feed emits Resync.
	Sessions SessionStore
	Feed     RevocationFeed
	Clock    kernel.Clock
	// Admins is the operator-configured allowlist used for oidc subjects;
	// single-user subjects are always admin.
	Admins []domain.SubjectRef
	Log    *slog.Logger
}

// Service is the authentication hot path.
type Service struct {
	accounts Accounts
	sessions SessionStore
	feed     RevocationFeed
	clock    kernel.Clock
	admins   domain.AdminRule
	log      *slog.Logger

	mu       sync.Mutex
	watchers map[string]map[*watcher]struct{} // by SessionID
}

// NewService returns a Service; every Config field but Admins and Log is required.
func NewService(c Config) *Service {
	log := c.Log
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		accounts: c.Accounts,
		sessions: c.Sessions,
		feed:     c.Feed,
		clock:    c.Clock,
		admins:   domain.Allowlist(c.Admins...),
		log:      log,
		watchers: make(map[string]map[*watcher]struct{}),
	}
}

func undetermined(op string, err error) error {
	return fmt.Errorf("identity/app: %s: %w: %w", op, identity.ErrUndetermined, err)
}

// Resolve maps a verified External to the caller's Principal. It only
// reads, except the first time a subject is seen without a login (local's
// fixed subject), when it registers the account. Store failures return
// identity.ErrUndetermined; an External without issuer or subject returns
// identity.ErrRejected.
func (s *Service) Resolve(ctx context.Context, ext identity.External) (kernel.Principal, error) {
	ref, err := domain.NewSubjectRef(ext.Issuer, ext.Subject)
	if err != nil {
		return kernel.Principal{}, fmt.Errorf("identity/app: resolve: %w: %w", identity.ErrRejected, err)
	}
	acc, _, err := account(ctx, s.accounts, ref, ext.Profile.DisplayName)
	if err != nil {
		return kernel.Principal{}, err
	}
	return domain.ResolvePrincipal(acc, domain.RuleFor(ref.Issuer.Kind(), s.admins)), nil
}

// account reads the account of ref, registering it under a new Owner with
// name when missing.
func account(ctx context.Context, accounts Accounts, ref domain.SubjectRef, name string) (domain.Account, uint64, error) {
	acc, ver, err := accounts.GetBySubject(ctx, ref)
	if err == nil {
		return acc, ver, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return domain.Account{}, 0, undetermined("get account", err)
	}
	owner, err := newOwnerID()
	if err != nil {
		return domain.Account{}, 0, undetermined("owner id", err)
	}
	acc, ev, err := domain.Register(ref, owner, name)
	if err != nil {
		return domain.Account{}, 0, fmt.Errorf("identity/app: register: %w: %w", identity.ErrRejected, err)
	}
	switch err := accounts.Create(ctx, acc, ev); {
	case err == nil:
		return acc, 1, nil
	case !errors.Is(err, domain.ErrSubjectConflict):
		return domain.Account{}, 0, undetermined("create account", err)
	}
	acc, ver, err = accounts.GetBySubject(ctx, ref)
	if err != nil {
		return domain.Account{}, 0, undetermined("reread account", err)
	}
	return acc, ver, nil
}

func newOwnerID() (kernel.OwnerID, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return kernel.ParseID[kernel.OwnerID](hex.EncodeToString(b[:]))
}
