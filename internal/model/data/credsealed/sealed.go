// Package credsealed seals channel keys into their DB column with
// AES-256-GCM and resolves sealed refs. The Binding is the associated data,
// so a ciphertext only opens for the channel and owner it was sealed for.
// It never loads keys: the host derives the channel-cred subkeys and hands
// them over by root-key id.
package credsealed

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// KeySize is the length of a channel-cred subkey (AES-256).
const KeySize = 32

// ErrKeyring: the keys given to New are unusable.
var ErrKeyring = errors.New("credsealed: invalid keyring")

// Sealed is the sealed provider and the sealer. Its key table is read-only
// after New, so it is safe for concurrent use without locks.
type Sealed struct {
	current string
	aeads   map[string]cipher.AEAD
}

var (
	_ app.CredentialSource = (*Sealed)(nil)
	_ app.CredentialSealer = (*Sealed)(nil)
)

// New takes the channel-cred subkeys by root-key id; Seal uses current,
// Resolve accepts every id in keys. current must be one of keys.
func New(current string, keys map[string][]byte) (*Sealed, error) {
	if _, ok := keys[current]; !ok || current == "" {
		return nil, fmt.Errorf("%w: current key id %q not in keys", ErrKeyring, current)
	}
	s := &Sealed{current: current, aeads: make(map[string]cipher.AEAD, len(keys))}
	for id, k := range keys {
		if len(k) != KeySize {
			return nil, fmt.Errorf("%w: key %q is %d bytes, want %d", ErrKeyring, id, len(k), KeySize)
		}
		block, err := aes.NewCipher(k)
		if err != nil {
			return nil, fmt.Errorf("%w: key %q: %w", ErrKeyring, id, err)
		}
		if s.aeads[id], err = cipher.NewGCM(block); err != nil {
			return nil, fmt.Errorf("%w: key %q: %w", ErrKeyring, id, err)
		}
	}
	return s, nil
}

// Seal encrypts plaintext under the current key. Payload is nonce||ciphertext.
func (s *Sealed) Seal(ctx context.Context, b domain.Binding, plaintext kernel.Secret) (domain.CredentialRef, error) {
	if err := ctx.Err(); err != nil {
		return domain.CredentialRef{}, err
	}
	aead := s.aeads[s.current]
	nonce := make([]byte, aead.NonceSize(), aead.NonceSize()+len(plaintext.Reveal())+aead.Overhead())
	rand.Read(nonce)
	payload := aead.Seal(nonce, nonce, []byte(plaintext.Reveal()), associatedData(b))
	return domain.CredentialRef{Kind: domain.RefSealed, KeyID: s.current, Payload: payload}, nil
}

// Resolve opens a sealed ref. Errors never carry the payload or plaintext.
func (s *Sealed) Resolve(ctx context.Context, b domain.Binding, ref domain.CredentialRef) (kernel.Secret, error) {
	if err := ctx.Err(); err != nil {
		return kernel.Secret{}, err
	}
	if ref.Kind != domain.RefSealed {
		return kernel.Secret{}, fmt.Errorf("%w: kind %q", app.ErrUnsupportedRef, ref.Kind)
	}
	aead, ok := s.aeads[ref.KeyID]
	if !ok {
		return kernel.Secret{}, fmt.Errorf("%w: unknown key id %q", app.ErrCredentialUndecryptable, ref.KeyID)
	}
	if len(ref.Payload) == 0 {
		return kernel.Secret{}, app.ErrCredentialNotFound
	}
	n := aead.NonceSize()
	if len(ref.Payload) < n+aead.Overhead() {
		return kernel.Secret{}, fmt.Errorf("%w: payload too short", app.ErrCredentialUndecryptable)
	}
	plain, err := aead.Open(nil, ref.Payload[:n], ref.Payload[n:], associatedData(b))
	if err != nil {
		return kernel.Secret{}, fmt.Errorf("%w: authentication failed", app.ErrCredentialUndecryptable)
	}
	if len(plain) == 0 {
		return kernel.Secret{}, app.ErrCredentialNotFound
	}
	return kernel.NewSecret(string(plain)), nil
}

// associatedData encodes b unambiguously: each field is length-prefixed, so
// no two Bindings share an encoding.
func associatedData(b domain.Binding) []byte {
	ad := []byte("mochy/channel-cred/v1")
	for _, f := range []string{string(b.ChannelID), string(b.Owner)} {
		ad = binary.AppendUvarint(ad, uint64(len(f)))
		ad = append(ad, f...)
	}
	return ad
}
