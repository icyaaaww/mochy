package app

import (
	"context"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/identity/domain"
)

// ImportAccount registers an old user's account under the Owner asked, or
// a fresh one; a subject already registered is that account when the
// Owner agrees, and a conflict otherwise; the first login resolves to it.
func TestImportAccount(t *testing.T) {
	ctx := context.Background()
	accs := newFakeAccounts()
	u := NewImportAccount(accs)
	got, err := u.Do(ctx, "https://idp", "310492837465019283", "310492837465019283", "Al")
	if err != nil || got != "310492837465019283" {
		t.Fatalf("Do = %q, %v", got, err)
	}
	fresh, err := u.Do(ctx, "https://idp", "auth0|bob", "", "")
	if err != nil || len(fresh) != 32 {
		t.Fatalf("a fresh owner %q, %v", fresh, err)
	}
	if again, err := u.Do(ctx, "https://idp", "auth0|bob", "", ""); err != nil || again != fresh {
		t.Fatalf("the same subject again %q, %v", again, err)
	}
	if _, err := u.Do(ctx, "https://idp", "auth0|bob", "another", ""); !errors.Is(err, ErrOwnerTaken) {
		t.Fatalf("another owner for a registered subject: %v", err)
	}
	if _, err := u.Do(ctx, "", "x", "", ""); err == nil {
		t.Fatal("an account without an issuer registered")
	}
	acc, _, err := accs.GetBySubject(ctx, domain.SubjectRef{Issuer: "https://idp", Subject: "310492837465019283"})
	if err != nil || acc.DisplayName() != "Al" {
		t.Fatalf("stored account %+v, %v", acc.Snapshot(), err)
	}
}
