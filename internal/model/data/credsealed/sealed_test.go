package credsealed_test

import (
	"bytes"
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/app/credtest"
	"github.com/mochyai/mochy/internal/model/data/credsealed"
	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/testkit/contract"
)

// root is one root key as the host holds it: id and the derived subkeys.
type root struct {
	id                   string
	channel, egressRelay []byte
}

// newRoot derives like the host does: KeyID from HKDF(root, "key-id"),
// one subkey per purpose label.
func newRoot(t *testing.T, material string) root {
	t.Helper()
	derive := func(info string, n int) []byte {
		k, err := hkdf.Key(sha256.New, []byte(material), nil, info, n)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	return root{id: hex.EncodeToString(derive("key-id", 8)),
		channel: derive("channel-cred", credsealed.KeySize), egressRelay: derive("egress-relay", credsealed.KeySize)}
}

func mustNew(t *testing.T, current string, keys map[string][]byte) *credsealed.Sealed {
	t.Helper()
	s, err := credsealed.New(current, keys)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func fixture(t *testing.T) credtest.Fixture {
	a, b := newRoot(t, "root-a"), newRoot(t, "root-b")
	s := mustNew(t, a.id, map[string][]byte{a.id: a.channel})
	put := func(t *testing.T, bd domain.Binding, plain string) domain.CredentialRef {
		ref, err := s.Seal(context.Background(), bd, kernel.NewSecret(plain))
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	return credtest.Fixture{
		Source: s,
		Put:    put,
		Missing: func(t *testing.T, bd domain.Binding) []domain.CredentialRef {
			return []domain.CredentialRef{{Kind: domain.RefSealed, KeyID: a.id}, put(t, bd, "")}
		},
		Foreign:        []domain.CredentialRef{{Kind: domain.RefEnv, Payload: []byte("OPENAI_API_KEY")}, {Kind: "vault"}},
		BindingChecked: true,
		Rotate: func(t *testing.T) credtest.Rotation {
			demoted := mustNew(t, b.id, map[string][]byte{a.id: a.channel, b.id: b.channel})
			dropped := mustNew(t, b.id, map[string][]byte{b.id: b.channel})
			return credtest.Rotation{Demoted: credtest.Keyring{Source: demoted, Sealer: demoted},
				Dropped: credtest.Keyring{Source: dropped, Sealer: dropped}}
		},
		BadKeyring: func() error {
			_, err := credsealed.New(b.id, map[string][]byte{a.id: a.channel})
			return err
		},
		OtherDomain: mustNew(t, a.id, map[string][]byte{a.id: a.egressRelay}),
		NotApplicable: contract.NotApplicable{
			"Disallowed": "sealed refs carry their ciphertext; there is no allowlist",
			"KeyID":      "the key id is the host's to derive; host/wire tests it",
			"Zero":       "it resolves the values it holds; only the zero source resolves every ref to nothing",
		},
	}
}

func TestContract(t *testing.T) { credtest.Run(t, fixture) }

func TestContractThroughCredentials(t *testing.T) {
	credtest.Run(t, func(t *testing.T) credtest.Fixture {
		f := fixture(t)
		s := f.Source.(*credsealed.Sealed)
		f.Source = app.NewCredentials(s, nil, nil, s)
		return f
	})
}

func TestNewRejects(t *testing.T) {
	k := bytes.Repeat([]byte{1}, credsealed.KeySize)
	tests := []struct {
		name    string
		current string
		keys    map[string][]byte
	}{
		{"empty current", "", map[string][]byte{"": k}},
		{"current absent", "b", map[string][]byte{"a": k}},
		{"short key", "a", map[string][]byte{"a": k[:16]}},
		{"short decrypt-only key", "a", map[string][]byte{"a": k, "b": k[:31]}},
	}
	for _, tt := range tests {
		if _, err := credsealed.New(tt.current, tt.keys); !errors.Is(err, credsealed.ErrKeyring) {
			t.Errorf("%s: err = %v, want ErrKeyring", tt.name, err)
		}
	}
}

func TestSealIsRandomizedAndTamperEvident(t *testing.T) {
	r := newRoot(t, "root-a")
	s := mustNew(t, r.id, map[string][]byte{r.id: r.channel})
	ctx, b := context.Background(), domain.Binding{ChannelID: "ch-1", Owner: "alice"}
	x, _ := s.Seal(ctx, b, kernel.NewSecret("sk-1"))
	y, _ := s.Seal(ctx, b, kernel.NewSecret("sk-1"))
	if bytes.Equal(x.Payload, y.Payload) || x.KeyID != r.id {
		t.Fatalf("two seals: equal payloads or key id %q", x.KeyID)
	}
	if bytes.Contains(x.Payload, []byte("sk-1")) {
		t.Fatal("payload holds the plaintext")
	}
	for i := range x.Payload {
		bad := x
		bad.Payload = bytes.Clone(x.Payload)
		bad.Payload[i] ^= 1
		if _, err := s.Resolve(ctx, b, bad); !errors.Is(err, app.ErrCredentialUndecryptable) {
			t.Fatalf("flipped byte %d: err = %v", i, err)
		}
	}
	short := x
	short.Payload = x.Payload[:5]
	if _, err := s.Resolve(ctx, b, short); !errors.Is(err, app.ErrCredentialUndecryptable) {
		t.Fatalf("short payload: err = %v", err)
	}
}

// Field boundaries are part of the associated data: moving bytes between
// ChannelID and Owner must not open the ciphertext.
func TestBindingFieldsAreSeparated(t *testing.T) {
	r := newRoot(t, "root-a")
	s := mustNew(t, r.id, map[string][]byte{r.id: r.channel})
	ctx := context.Background()
	ref, _ := s.Seal(ctx, domain.Binding{ChannelID: "ab", Owner: "c"}, kernel.NewSecret("sk"))
	if _, err := s.Resolve(ctx, domain.Binding{ChannelID: "a", Owner: "bc"}, ref); !errors.Is(err, app.ErrCredentialUndecryptable) {
		t.Fatalf("shifted binding: err = %v", err)
	}
}
