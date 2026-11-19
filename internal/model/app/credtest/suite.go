// Package credtest is the contract suite of model/app.CredentialSource and
// an in-memory provider for model use case tests, which passes the suite.
package credtest

import (
	"context"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/testkit/contract"
)

// Fixture describes one provider. Every optional field below is a
// capability by its field name; a provider without one names it in
// NotApplicable with the reason, and a case needing an undeclared missing
// capability fails.
type Fixture struct {
	Source app.CredentialSource
	// Put makes plain resolvable for b and returns its ref. A second Put
	// for the same b changes the underlying value (env: same variable).
	// nil for providers that hold no values.
	Put func(t *testing.T, b domain.Binding, plain string) domain.CredentialRef
	// Missing returns refs for b that name no value or an empty one.
	Missing func(t *testing.T, b domain.Binding) []domain.CredentialRef
	// Foreign are refs of kinds this provider does not handle.
	Foreign []domain.CredentialRef
	// Disallowed returns a ref to a set value outside the env allowlist.
	Disallowed func(t *testing.T) domain.CredentialRef
	// BindingChecked: a different Binding must fail to decrypt (sealed).
	BindingChecked bool
	// Rotate rebuilds the provider around the material behind Put.
	Rotate func(t *testing.T) Rotation
	// BadKeyring constructs the provider with current absent from its keys.
	BadKeyring func() error
	// Zero: every ref resolves to the zero Secret (credzero).
	Zero bool
	// KeyID is the host's key-id derivation from root key material.
	KeyID func(material []byte) string
	// OtherDomain is the provider built on an egress-relay or
	// machine-relay subkey of the same root.
	OtherDomain app.CredentialSource
	// NotApplicable says why the provider lacks each capability it lacks.
	NotApplicable contract.NotApplicable
}

var capabilities = []string{"Put", "Missing", "Foreign", "Disallowed", "BindingChecked", "Rotate", "BadKeyring", "Zero", "KeyID", "OtherDomain"}

// has reports which capabilities f has.
func (f Fixture) has() map[string]bool {
	return map[string]bool{
		"Put": f.Put != nil, "Missing": f.Missing != nil, "Foreign": len(f.Foreign) > 0,
		"Disallowed": f.Disallowed != nil, "BindingChecked": f.BindingChecked, "Rotate": f.Rotate != nil,
		"BadKeyring": f.BadKeyring != nil, "Zero": f.Zero, "KeyID": f.KeyID != nil, "OtherDomain": f.OtherDomain != nil,
	}
}

// Rotation is the provider after a key rotation: Demoted has a new current
// key and the old one decrypt-only; Dropped has only the new key.
type Rotation struct {
	Demoted, Dropped Keyring
}

type Keyring struct {
	Source app.CredentialSource
	Sealer app.CredentialSealer
}

// Run runs every case; mk builds a fresh fixture per case. A case runs
// when the provider has every capability it needs, and skips with the
// declared reason of the first one it lacks.
func Run(t *testing.T, mk func(t *testing.T) Fixture) {
	cases := []struct {
		name  string
		run   func(t *testing.T, f Fixture)
		needs []string
	}{
		{"RoundTrip", roundTrip, []string{"Put"}},
		{"Missing", missing, []string{"Missing"}},
		{"NoCache", noCache, []string{"Put"}},
		{"Concurrent", concurrent, nil},
		{"CtxCanceled", ctxCanceled, nil},
		{"Redaction", redaction, nil},
		{"RedactionNested", redactionNested, nil},
		{"BindingMismatch", bindingMismatch, []string{"BindingChecked", "Put"}},
		{"KeyRotation", keyRotation, []string{"Rotate", "Put"}},
		{"StartupKeyring", startupKeyring, []string{"BadKeyring"}},
		{"Allowlist", allowlist, []string{"Disallowed"}},
		{"WrongKind", wrongKind, []string{"Foreign"}},
		{"ZeroForAnyRef", zeroForAnyRef, []string{"Zero"}},
		{"KeyIDFingerprint", keyIDFingerprint, []string{"KeyID"}},
		{"DomainSeparation", domainSeparation, []string{"OtherDomain", "Put"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := mk(t)
			if f.Source == nil {
				t.Fatal("fixture must set Source")
			}
			f.NotApplicable.Known(t, capabilities...)
			has := f.has()
			for _, n := range c.needs {
				f.NotApplicable.Need(t, n, has[n])
			}
			c.run(t, f)
		})
	}
}

var (
	alice = domain.Binding{ChannelID: "ch-1", Owner: "alice"}
	plain = "sk-contract-plaintext-4242"
)

// resolve calls Source and checks the closed failure classification.
func resolve(t *testing.T, ctx context.Context, src app.CredentialSource, b domain.Binding,
	ref domain.CredentialRef) (kernel.Secret, error) {
	t.Helper()
	s, err := src.Resolve(ctx, b, ref)
	if err != nil && !errors.Is(err, app.ErrCredentialNotFound) && !errors.Is(err, app.ErrCredentialUndecryptable) &&
		!errors.Is(err, app.ErrUnsupportedRef) && !errors.Is(err, ctx.Err()) {
		t.Fatalf("Resolve error %v is outside the closed classification", err)
	}
	if err != nil && s.Reveal() != "" {
		t.Fatal("Resolve returned a value with an error")
	}
	return s, err
}

func expect(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
}
