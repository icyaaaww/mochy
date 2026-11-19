package data_test

import (
	"context"
	"testing"

	identitydata "github.com/mochyai/mochy/internal/identity/data"
	"github.com/mochyai/mochy/internal/identity/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// testNames reads several owners' subject and display name in one query;
// an unknown owner is left out.
func testNames(t *testing.T, db store.DB) {
	ctx := context.Background()
	accts := identitydata.NewAccounts(db)
	a := newAccount(t, "https://idp.example", "Ann")
	b := newAccount(t, "https://idp.example", "")
	for _, acc := range []domain.Account{a, b} {
		ev := domain.AccountRegistered{}
		must(t, "create", accts.Create(ctx, acc, ev))
	}
	got, err := accts.Names(ctx, []kernel.OwnerID{a.Owner(), b.Owner(), "own-unknown"})
	must(t, "names", err)
	if len(got) != 2 || got[a.Owner()].Subject != a.Ref().Subject || got[a.Owner()].DisplayName != "Ann" ||
		got[b.Owner()].DisplayName != string(b.DisplayName()) {
		t.Fatalf("names = %+v", got)
	}
	if got, err := accts.Names(ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("no owners = %v %v", got, err)
	}
}
