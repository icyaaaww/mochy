package app

import (
	"context"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
)

// Entry is how an owner is named to an admin.
type Entry struct {
	Subject, DisplayName string
}

// Names reads owners' entries in one read; an unknown owner is left out.
// identity/data's Accounts implements it.
type Names interface {
	Names(ctx context.Context, owners []kernel.OwnerID) (map[kernel.OwnerID]Entry, error)
}

// Directory names other owners for the admin's site usage summary, which
// labels each owner's row as the old summary did. It is the only read of
// another owner's profile and needs an admin caller.
type Directory struct{ names Names }

func NewDirectory(n Names) *Directory { return &Directory{names: n} }

// Names is identity.ErrNotAdmin for a caller who is not an admin.
func (d *Directory) Names(ctx context.Context, owners []kernel.OwnerID) (map[kernel.OwnerID]Entry, error) {
	if err := identity.RequireAdmin(ctx); err != nil {
		return nil, err
	}
	return d.names.Names(ctx, owners)
}
