package app

import (
	"context"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
)

type fakeNames map[kernel.OwnerID]Entry

func (f fakeNames) Names(_ context.Context, owners []kernel.OwnerID) (map[kernel.OwnerID]Entry, error) {
	out := map[kernel.OwnerID]Entry{}
	for _, o := range owners {
		if e, ok := f[o]; ok {
			out[o] = e
		}
	}
	return out, nil
}

// TestDirectory: an admin reads other owners' subject and display name (the
// site usage summary labels its rows with them); nobody else does.
func TestDirectory(t *testing.T) {
	d := NewDirectory(fakeNames{"o1": {Subject: "s1", DisplayName: "Ann"}})
	admin := identity.WithPrincipal(context.Background(), kernel.Principal{Owner: "o9", Admin: true})
	got, err := d.Names(admin, []kernel.OwnerID{"o1", "o2"})
	if err != nil || len(got) != 1 || got["o1"] != (Entry{"s1", "Ann"}) {
		t.Fatalf("admin = %v %v", got, err)
	}
	user := identity.WithPrincipal(context.Background(), kernel.Principal{Owner: "o1"})
	if _, err := d.Names(user, []kernel.OwnerID{"o1"}); !errors.Is(err, identity.ErrNotAdmin) {
		t.Fatalf("non-admin: %v; want ErrNotAdmin", err)
	}
}
