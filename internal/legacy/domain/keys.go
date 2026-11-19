// Package domain holds the rules that turn the old system's database into
// the values the new contexts restore: where the old channel-key master key
// came from, how an old user becomes an Owner, and the historical shapes
// the old backfills handled.
package domain

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// ErrKey: the configured old key is not 64 hex digits, as the old server
// refused it at start.
var ErrKey = errors.New("legacy: PROVIDER_ENCRYPTION_KEY must be 64 hex digits")

// ErrUndecryptable: a stored channel key does not open under the old key.
// After a DSN change without a dedicated key the old server could not open
// it either.
var ErrUndecryptable = errors.New("legacy: channel key does not open under the old key")

// OldKey is the old deployment's channel-key master key: the hex-decoded
// PROVIDER_ENCRYPTION_KEY, or, when it is empty after trimming, sha256 of
// the exact DSN the old server was given (its DATABASE_DSN, else
// database.dsn).
func OldKey(env, dsn string) ([]byte, error) {
	env = strings.TrimSpace(env)
	if env == "" {
		h := sha256.Sum256([]byte(dsn))
		return h[:], nil
	}
	k, err := hex.DecodeString(env)
	if err != nil || len(k) != 32 {
		return nil, ErrKey
	}
	return k, nil
}

// RootKey is the new root key that keeps what upstream sees: its hex form
// decodes back to the old key, under which the new system hashes users as
// the old one did, HMAC-SHA256 of the user.
func RootKey(old []byte) string { return hex.EncodeToString(old) }

// Decrypt opens a stored channel key: a 12-byte nonce, then the AES-256-GCM
// ciphertext and tag, no associated data.
func Decrypt(key, sealed []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrUndecryptable, err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrUndecryptable, err)
	}
	n := gcm.NonceSize()
	if len(sealed) < n {
		return "", fmt.Errorf("%w: ciphertext too short", ErrUndecryptable)
	}
	plain, err := gcm.Open(nil, sealed[:n], sealed[n:], nil)
	if err != nil {
		return "", ErrUndecryptable
	}
	return string(plain), nil
}
