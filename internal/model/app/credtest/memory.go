package credtest

import (
	"context"
	"crypto/rand"
	"fmt"
	"sync"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/testkit/contract"
)

// MemoryKeyID is the KeyID of every ref Memory seals.
const MemoryKeyID = "memory"

// Memory is an in-memory sealed provider and sealer for model use case
// tests: Payload is a random handle, the plaintext stays in the map.
type Memory struct {
	mu   sync.Mutex
	vals map[string]memEntry
}

type memEntry struct {
	b     domain.Binding
	plain string
}

func NewMemory() *Memory { return &Memory{vals: map[string]memEntry{}} }

func (m *Memory) Seal(ctx context.Context, b domain.Binding, plaintext kernel.Secret) (domain.CredentialRef, error) {
	if err := ctx.Err(); err != nil {
		return domain.CredentialRef{}, err
	}
	h := rand.Text()
	m.mu.Lock()
	m.vals[h] = memEntry{b: b, plain: plaintext.Reveal()}
	m.mu.Unlock()
	return domain.CredentialRef{Kind: domain.RefSealed, KeyID: MemoryKeyID, Payload: []byte(h)}, nil
}

func (m *Memory) Resolve(ctx context.Context, b domain.Binding, ref domain.CredentialRef) (kernel.Secret, error) {
	if err := ctx.Err(); err != nil {
		return kernel.Secret{}, err
	}
	if ref.Kind != domain.RefSealed {
		return kernel.Secret{}, fmt.Errorf("%w: kind %q", app.ErrUnsupportedRef, ref.Kind)
	}
	if ref.KeyID != MemoryKeyID {
		return kernel.Secret{}, fmt.Errorf("%w: unknown key id", app.ErrCredentialUndecryptable)
	}
	m.mu.Lock()
	e, ok := m.vals[string(ref.Payload)]
	m.mu.Unlock()
	switch {
	case !ok || e.plain == "":
		return kernel.Secret{}, app.ErrCredentialNotFound
	case e.b != b:
		return kernel.Secret{}, app.ErrCredentialUndecryptable
	}
	return kernel.NewSecret(e.plain), nil
}

// MemoryFixture is Memory's contract fixture.
func MemoryFixture(t *testing.T) Fixture {
	m := NewMemory()
	put := func(t *testing.T, b domain.Binding, plain string) domain.CredentialRef {
		ref, err := m.Seal(context.Background(), b, kernel.NewSecret(plain))
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	return Fixture{
		Source: m,
		Put:    put,
		Missing: func(t *testing.T, b domain.Binding) []domain.CredentialRef {
			return []domain.CredentialRef{
				{Kind: domain.RefSealed, KeyID: MemoryKeyID, Payload: []byte("absent")},
				put(t, b, ""),
			}
		},
		Foreign:        []domain.CredentialRef{{Kind: domain.RefEnv, Payload: []byte("OPENAI_API_KEY")}, {Kind: "vault"}},
		BindingChecked: true,
		NotApplicable: contract.NotApplicable{
			"Disallowed":  "the in-memory provider has no allowlist",
			"Rotate":      "the in-memory provider has one fixed key",
			"BadKeyring":  "the in-memory provider has no keyring to misconfigure",
			"KeyID":       "the in-memory key id is a constant",
			"OtherDomain": "the in-memory provider has one key and no subkeys",
			"Zero":        "it resolves the values it holds; only the zero source resolves every ref to nothing",
		},
	}
}
