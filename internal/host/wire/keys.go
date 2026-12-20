package wire

import (
	"context"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"

	"github.com/mochyai/mochy/internal/host/app"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
)

// Subkey purposes; a ciphertext of one purpose never opens under another.
const (
	PurposeChannelCred = "channel-cred"
	// PurposeEgressRelay seals the auth headers egress hands to a relay
	// (the user's browser or machine); no sender uses it until those relays land.
	PurposeEgressRelay  = "egress-relay"
	PurposeMachineRelay = "machine-relay"
	// PurposeFilesPut signs the cloud space's upload grants, which any
	// process of the deployment honours.
	PurposeFilesPut = "files-put"
	// PurposeWebCred seals the hosted web provider keys users save.
	PurposeWebCred = "web-cred"
	// PurposePreviewCookie signs isolated preview origin cookies.
	PurposePreviewCookie = "preview-cookie"
)

// Keys are the subkeys derived from the root key. KeyID is the root key's
// fingerprint, recorded in every sealed ref. UserHash keys the hash of a
// user a deployment channel sends upstream: the root key's bytes, so an
// imported deployment whose root key is the old key in hex hashes every
// user as the old system did.
type Keys struct {
	KeyID         string
	ChannelCred   []byte
	EgressRelay   []byte
	MachineRelay  []byte
	FilesPut      []byte
	WebCred       []byte
	PreviewCookie []byte
	UserHash      []byte
}

// RootKey returns the configured root key; a single-process form without
// one reads the store and generates the key on first boot. Sealed data
// under a lost key is caught afterwards by the keyring check.
func RootKey(configured kernel.Secret, single bool, ks app.RootKeyStore) (kernel.Secret, error) {
	if configured.Reveal() != "" {
		return configured, nil
	}
	if !single {
		return kernel.Secret{}, app.ErrRootKeyRequired
	}
	k, err := ks.Load()
	if !errors.Is(err, app.ErrNoRootKey) {
		return k, err
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return kernel.Secret{}, err
	}
	k = kernel.NewSecret(hex.EncodeToString(b[:]))
	switch err := ks.Create(k); {
	case errors.Is(err, app.ErrExists):
		return ks.Load()
	case err != nil:
		return kernel.Secret{}, err
	}
	return k, nil
}

// DeriveKeys derives the subkeys with HKDF-SHA256.
func DeriveKeys(root kernel.Secret) (Keys, error) {
	secret := []byte(root.Reveal())
	if len(secret) == 0 {
		return Keys{}, app.ErrRootKeyRequired
	}
	sum := sha256.Sum256(secret)
	k := Keys{KeyID: hex.EncodeToString(sum[:8]), UserHash: rootBytes(secret)}
	for _, d := range []struct {
		purpose string
		out     *[]byte
	}{{PurposeChannelCred, &k.ChannelCred}, {PurposeEgressRelay, &k.EgressRelay}, {PurposeMachineRelay, &k.MachineRelay},
		{PurposeFilesPut, &k.FilesPut}, {PurposeWebCred, &k.WebCred}, {PurposePreviewCookie, &k.PreviewCookie}} {
		key, err := hkdf.Key(sha256.New, secret, nil, "mochy/"+d.purpose, 32)
		if err != nil {
			return Keys{}, fmt.Errorf("wire: derive %s: %w", d.purpose, err)
		}
		*d.out = key
	}
	return k, nil
}

// rootBytes is a root key of 64 hex digits, the form generated and
// imported keys take, decoded; any other root key as it is written.
func rootBytes(secret []byte) []byte {
	if len(secret) == 64 {
		if b, err := hex.DecodeString(string(secret)); err == nil {
			return b
		}
	}
	return secret
}

// ReportKeyring runs model's keyring check and logs what it finds. It
// never stops the start: a credential the keys cannot open fails only its
// channel, at call time, as the old system's decrypt_failed did
// (F:model#68).
func ReportKeyring(ctx context.Context, k interface {
	Run(ctx context.Context) (modelapp.KeyringReport, error)
}) {
	r, err := k.Run(ctx)
	switch {
	case errors.Is(err, modelapp.ErrKeyringMismatch):
		slog.WarnContext(ctx, "wire: channels whose key the root key cannot open fail until re-keyed",
			"checked", r.Checked, "unreadable", r.Unreadable)
	case err != nil:
		slog.WarnContext(ctx, "wire: keyring check", "err", err)
	}
}
