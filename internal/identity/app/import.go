package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/identity/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// ErrOwnerTaken: an imported account asks for an Owner another subject
// holds, or its subject is registered under another Owner.
var ErrOwnerTaken = errors.New("identity: imported owner conflicts with an account")

// ImportAccount registers the account of an old system's user before the
// user's rows are written under its Owner, so the user's first login
// resolves to them. owner "" takes a fresh one. A subject already
// registered under the same Owner (or, for "", any) is that account.
type ImportAccount struct{ accounts Accounts }

func NewImportAccount(a Accounts) *ImportAccount { return &ImportAccount{accounts: a} }

func (u *ImportAccount) Do(ctx context.Context, issuer, subject string, owner kernel.OwnerID, name string) (kernel.OwnerID, error) {
	ref, err := domain.NewSubjectRef(issuer, subject)
	if err != nil {
		return "", err
	}
	if acc, _, err := u.accounts.GetBySubject(ctx, ref); err == nil {
		if owner != "" && acc.Owner() != owner {
			return "", fmt.Errorf("%w: %s is %s", ErrOwnerTaken, subject, acc.Owner())
		}
		return acc.Owner(), nil
	} else if !errors.Is(err, ErrNotFound) {
		return "", err
	}
	if owner == "" {
		if owner, err = newOwnerID(); err != nil {
			return "", err
		}
	}
	acc, ev, err := domain.Register(ref, owner, name)
	if err != nil {
		return "", err
	}
	if err := u.accounts.Create(ctx, acc, ev); err != nil {
		if errors.Is(err, domain.ErrSubjectConflict) {
			return "", fmt.Errorf("%w: %w", ErrOwnerTaken, err)
		}
		return "", err
	}
	return owner, nil
}
