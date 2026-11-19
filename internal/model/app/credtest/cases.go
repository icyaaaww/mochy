package credtest

import (
	"context"
	"sync"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

func roundTrip(t *testing.T, f Fixture) {
	ref := f.Put(t, alice, plain)
	s, err := resolve(t, context.Background(), f.Source, alice, ref)
	if err != nil || s.Reveal() != plain {
		t.Fatalf("Resolve = %q, %v; want the stored plaintext", s.Reveal(), err)
	}
}

func missing(t *testing.T, f Fixture) {
	for i, ref := range f.Missing(t, alice) {
		_, err := resolve(t, context.Background(), f.Source, alice, ref)
		if err == nil {
			t.Fatalf("missing ref %d resolved", i)
		}
		expect(t, err, app.ErrCredentialNotFound)
	}
}

func noCache(t *testing.T, f Fixture) {
	ctx := context.Background()
	first := f.Put(t, alice, plain)
	if _, err := resolve(t, ctx, f.Source, alice, first); err != nil {
		t.Fatal(err)
	}
	second := f.Put(t, alice, plain+"-rotated")
	s, err := resolve(t, ctx, f.Source, alice, second)
	if err != nil || s.Reveal() != plain+"-rotated" {
		t.Fatalf("after change: Resolve = %q, %v", s.Reveal(), err)
	}
}

func concurrent(t *testing.T, f Fixture) {
	ref := domain.CredentialRef{Kind: domain.RefSealed, KeyID: "k", Payload: []byte("x")}
	want := ""
	if f.Put != nil {
		ref, want = f.Put(t, alice, plain), plain
	}
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := f.Source.Resolve(context.Background(), alice, ref)
			if f.Put != nil && err != nil {
				errs <- err.Error()
				return
			}
			if s.Reveal() != want {
				errs <- "different value"
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent Resolve: %s", e)
	}
}

func ctxCanceled(t *testing.T, f Fixture) {
	ref := domain.CredentialRef{Kind: domain.RefSealed, KeyID: "k", Payload: []byte("x")}
	if f.Put != nil {
		ref = f.Put(t, alice, plain)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := f.Source.Resolve(ctx, alice, ref)
	expect(t, err, context.Canceled)
}

func bindingMismatch(t *testing.T, f Fixture) {
	ref := f.Put(t, alice, plain)
	for _, b := range []domain.Binding{{ChannelID: alice.ChannelID, Owner: "bob"}, {ChannelID: "ch-2", Owner: alice.Owner}, {ChannelID: alice.ChannelID}} {
		_, err := resolve(t, context.Background(), f.Source, b, ref)
		expect(t, err, app.ErrCredentialUndecryptable)
	}
}

func keyRotation(t *testing.T, f Fixture) {
	ctx := context.Background()
	old := f.Put(t, alice, plain)
	r := f.Rotate(t)
	s, err := resolve(t, ctx, r.Demoted.Source, alice, old)
	if err != nil || s.Reveal() != plain {
		t.Fatalf("demoted key: Resolve old ref = %q, %v", s.Reveal(), err)
	}
	fresh, err := r.Demoted.Sealer.Seal(ctx, alice, kernel.NewSecret(plain))
	if err != nil {
		t.Fatal(err)
	}
	if fresh.KeyID == old.KeyID {
		t.Fatalf("new seal kept key id %q", old.KeyID)
	}
	if s, err := resolve(t, ctx, r.Dropped.Source, alice, fresh); err != nil || s.Reveal() != plain {
		t.Fatalf("new ref under new key only: %q, %v", s.Reveal(), err)
	}
	_, err = resolve(t, ctx, r.Dropped.Source, alice, old)
	expect(t, err, app.ErrCredentialUndecryptable)
}

func startupKeyring(t *testing.T, f Fixture) {
	if f.BadKeyring() == nil {
		t.Fatal("construction with current absent from keys succeeded")
	}
}

func allowlist(t *testing.T, f Fixture) {
	_, err := resolve(t, context.Background(), f.Source, alice, f.Disallowed(t))
	expect(t, err, app.ErrUnsupportedRef)
}

func wrongKind(t *testing.T, f Fixture) {
	for _, ref := range f.Foreign {
		_, err := resolve(t, context.Background(), f.Source, alice, ref)
		expect(t, err, app.ErrUnsupportedRef)
	}
}

func zeroForAnyRef(t *testing.T, f Fixture) {
	refs := []domain.CredentialRef{
		{Kind: domain.RefSealed, KeyID: "k", Payload: []byte("ct")},
		{Kind: domain.RefEnv, Payload: []byte("OPENAI_API_KEY")},
		{},
	}
	for i, ref := range refs {
		s, err := resolve(t, context.Background(), f.Source, alice, ref)
		if err != nil || s != (kernel.Secret{}) {
			t.Fatalf("ref %d: Resolve = %v, %v; want zero Secret and nil", i, s, err)
		}
	}
}

func keyIDFingerprint(t *testing.T, f Fixture) {
	a, b := []byte("root-material-a-0123456789abcdef"), []byte("root-material-b-0123456789abcdef")
	if f.KeyID(a) != f.KeyID(append([]byte(nil), a...)) {
		t.Fatal("same material gave different key ids")
	}
	if f.KeyID(a) == f.KeyID(b) {
		t.Fatal("different material gave the same key id")
	}
}

func domainSeparation(t *testing.T, f Fixture) {
	ref := f.Put(t, alice, plain)
	_, err := resolve(t, context.Background(), f.OtherDomain, alice, ref)
	expect(t, err, app.ErrCredentialUndecryptable)
}
