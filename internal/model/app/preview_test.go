package app

import (
	"context"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/domain"
)

// Several bindings at one location share one readiness check.
func TestPreviewChecksEachLocationOnce(t *testing.T) {
	e := newBindEnv(t, "a", "b", "c", "d")
	e.onMachine("machine", "c", "d")
	e.sender.notOK = map[egress.Location]bool{egress.LocationMachine: true}
	if _, err := e.router.Preview(t.Context(), owner, "m1", ""); err != nil {
		t.Fatal(err)
	}
	if e.sender.readies != 2 {
		t.Fatalf("Ready calls=%d, want one per distinct location", e.sender.readies)
	}
}

func TestCredentialsDispatch(t *testing.T) {
	ctx := context.Background()
	sealed, env := keyring{"k": true}, keyring{"": true}
	c := NewCredentials(sealed, env, nil, nil)
	s, err := c.Resolve(ctx, domain.Binding{}, domain.CredentialRef{Kind: domain.RefSealed, KeyID: "k", Payload: []byte("s")})
	if err != nil || s.Reveal() != "s" {
		t.Fatalf("sealed: %v", err)
	}
	s, err = c.Resolve(ctx, domain.Binding{}, domain.CredentialRef{Kind: domain.RefEnv, Payload: []byte("e")})
	if err != nil || s.Reveal() != "e" {
		t.Fatalf("env: %v", err)
	}
	if _, err := c.Resolve(ctx, domain.Binding{}, domain.CredentialRef{Kind: "vault"}); !errors.Is(err, ErrUnsupportedRef) {
		t.Fatalf("unknown kind: %v", err)
	}
	withDeploy := NewCredentials(sealed, env, system(t, "sk-d"), nil)
	s, err = withDeploy.Resolve(ctx, domain.Binding{}, domain.DeployCredential("managed:official").Ref)
	if err != nil || s.Reveal() != "sk-d" {
		t.Fatalf("deploy: %v", err)
	}
	noEnv := NewCredentials(sealed, nil, nil, nil)
	if _, err := noEnv.Resolve(ctx, domain.Binding{}, domain.CredentialRef{Kind: domain.RefEnv}); !errors.Is(err, ErrUnsupportedRef) {
		t.Fatalf("no env provider: %v", err)
	}
	if _, err := noEnv.Resolve(ctx, domain.Binding{}, domain.DeployCredential("official").Ref); !errors.Is(err, ErrUnsupportedRef) {
		t.Fatalf("no deploy provider: %v", err)
	}
	if _, err := noEnv.Seal(ctx, domain.Binding{}, kernel.NewSecret("x")); !errors.Is(err, ErrUnsupportedRef) {
		t.Fatalf("no sealer: %v", err)
	}
}
