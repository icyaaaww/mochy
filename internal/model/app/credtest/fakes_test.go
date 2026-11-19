package credtest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/testkit/contract"
)

// envFake resolves env refs under an allowlisted prefix, as credenv must.
type envFake struct{ prefix string }

func (e envFake) Resolve(ctx context.Context, _ domain.Binding, ref domain.CredentialRef) (kernel.Secret, error) {
	if err := ctx.Err(); err != nil {
		return kernel.Secret{}, err
	}
	name := string(ref.Payload)
	if ref.Kind != domain.RefEnv || !strings.HasPrefix(name, e.prefix) {
		return kernel.Secret{}, app.ErrUnsupportedRef
	}
	v, ok := os.LookupEnv(name)
	if !ok || v == "" {
		return kernel.Secret{}, fmt.Errorf("%w: %s", app.ErrCredentialNotFound, name)
	}
	return kernel.NewSecret(v), nil
}

func envRef(name string) domain.CredentialRef {
	return domain.CredentialRef{Kind: domain.RefEnv, Payload: []byte(name)}
}

func TestEnvShape(t *testing.T) {
	Run(t, func(t *testing.T) Fixture {
		return Fixture{
			Source: envFake{prefix: "MOCHY_CREDTEST_"},
			Put: func(t *testing.T, _ domain.Binding, plain string) domain.CredentialRef {
				t.Setenv("MOCHY_CREDTEST_KEY", plain)
				return envRef("MOCHY_CREDTEST_KEY")
			},
			Missing: func(t *testing.T, _ domain.Binding) []domain.CredentialRef {
				t.Setenv("MOCHY_CREDTEST_EMPTY", "")
				return []domain.CredentialRef{envRef("MOCHY_CREDTEST_ABSENT"), envRef("MOCHY_CREDTEST_EMPTY")}
			},
			Disallowed: func(t *testing.T) domain.CredentialRef {
				t.Setenv("OTHER_CREDTEST_KEY", "set")
				return envRef("OTHER_CREDTEST_KEY")
			},
			Foreign: []domain.CredentialRef{{Kind: domain.RefSealed, KeyID: "k", Payload: []byte("ct")}},
			NotApplicable: contract.NotApplicable{
				"BindingChecked": "an environment variable is the same for every binding",
				"Rotate":         "there is no key; the value is the variable",
				"BadKeyring":     "there is no keyring",
				"KeyID":          "there is no key material",
				"OtherDomain":    "there is no key to derive a subkey from",
				"Zero":           "it resolves the values it holds; only the zero source resolves every ref to nothing",
			},
		}
	})
}

// keyed seals under a current key id and opens only ids it holds, as
// credsealed must across a rotation.
type keyed struct {
	current string
	keys    map[string]bool
	vals    *sync.Map // handle -> memEntry
}

var errBadKeyring = errors.New("current key not in keys")

func newKeyed(current string, keys []string, vals *sync.Map) (*keyed, error) {
	k := &keyed{current: current, keys: map[string]bool{}, vals: vals}
	for _, id := range keys {
		k.keys[id] = true
	}
	if !k.keys[current] {
		return nil, errBadKeyring
	}
	return k, nil
}

func (k *keyed) Seal(_ context.Context, b domain.Binding, p kernel.Secret) (domain.CredentialRef, error) {
	h := rand.Text()
	k.vals.Store(h, memEntry{b: b, plain: p.Reveal()})
	return domain.CredentialRef{Kind: domain.RefSealed, KeyID: k.current, Payload: []byte(h)}, nil
}

func (k *keyed) Resolve(ctx context.Context, b domain.Binding, ref domain.CredentialRef) (kernel.Secret, error) {
	if err := ctx.Err(); err != nil {
		return kernel.Secret{}, err
	}
	if ref.Kind != domain.RefSealed {
		return kernel.Secret{}, app.ErrUnsupportedRef
	}
	if !k.keys[ref.KeyID] {
		return kernel.Secret{}, app.ErrCredentialUndecryptable
	}
	v, ok := k.vals.Load(string(ref.Payload))
	if !ok || v.(memEntry).plain == "" {
		return kernel.Secret{}, app.ErrCredentialNotFound
	}
	if v.(memEntry).b != b {
		return kernel.Secret{}, app.ErrCredentialUndecryptable
	}
	return kernel.NewSecret(v.(memEntry).plain), nil
}

// otherDomain holds a key id the channel-cred ciphertexts never carry.
var otherDomain, _ = newKeyed("relay", []string{"relay"}, new(sync.Map))

func TestSealedShape(t *testing.T) {
	Run(t, func(t *testing.T) Fixture {
		vals := new(sync.Map)
		k1, _ := newKeyed("k1", []string{"k1"}, vals)
		put := func(t *testing.T, b domain.Binding, plain string) domain.CredentialRef {
			ref, _ := k1.Seal(context.Background(), b, kernel.NewSecret(plain))
			return ref
		}
		return Fixture{
			Source: k1,
			Put:    put,
			Missing: func(t *testing.T, b domain.Binding) []domain.CredentialRef {
				return []domain.CredentialRef{put(t, b, "")}
			},
			Foreign:        []domain.CredentialRef{envRef("OPENAI_API_KEY")},
			BindingChecked: true,
			Rotate: func(t *testing.T) Rotation {
				demoted, _ := newKeyed("k2", []string{"k1", "k2"}, vals)
				dropped, _ := newKeyed("k2", []string{"k2"}, vals)
				return Rotation{Demoted: Keyring{demoted, demoted}, Dropped: Keyring{dropped, dropped}}
			},
			BadKeyring: func() error { _, err := newKeyed("k9", []string{"k1"}, vals); return err },
			KeyID: func(m []byte) string {
				h := sha256.Sum256(m)
				return hex.EncodeToString(h[:8])
			},
			OtherDomain: otherDomain,
			NotApplicable: contract.NotApplicable{
				"Disallowed": "sealed refs carry their ciphertext; there is no allowlist",
				"Zero":       "it resolves the values it holds; only the zero source resolves every ref to nothing",
			},
		}
	})
}
