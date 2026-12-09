package data

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/identity/app"
	"github.com/mochyai/mochy/internal/identity/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// Avatars is app.AvatarFiles on the owner's own cloud space: each avatar
// is a file under domain.AvatarPrefix, written and read as the owner.
type Avatars struct{ Space *filesapp.Space }

var _ app.AvatarFiles = Avatars{}

func avatarPath(key domain.FileKey) (filesdomain.Path, error) {
	return filesdomain.ParsePath(string(key))
}

func (a Avatars) Put(ctx context.Context, owner kernel.OwnerID, contentType string, data []byte) (domain.FileKey, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	key := domain.FileKey(domain.AvatarPrefix + "avatar-" + hex.EncodeToString(b[:]))
	p, err := avatarPath(key)
	if err != nil {
		return "", err
	}
	if _, err := a.Space.Put(ctx, owner, p, data, contentType, nil); err != nil {
		return "", fmt.Errorf("identity/data: put avatar: %w", err)
	}
	return key, nil
}

// Open returns app.ErrNotFound when the file is gone (the user deleted it
// from the cloud space).
func (a Avatars) Open(ctx context.Context, owner kernel.OwnerID, key domain.FileKey) (io.ReadCloser, string, error) {
	p, err := avatarPath(key)
	if err != nil {
		return nil, "", fmt.Errorf("identity/data: avatar: %w: %w", app.ErrNotFound, err)
	}
	v, rc, err := a.Space.Read(ctx, owner, p, 0, -1)
	if errors.Is(err, filesdomain.ErrNotFound) {
		return nil, "", fmt.Errorf("identity/data: avatar: %w: %w", app.ErrNotFound, err)
	}
	if err != nil {
		return nil, "", fmt.Errorf("identity/data: read avatar: %w", err)
	}
	return rc, v.MediaType, nil
}

// Delete is idempotent: a missing file, or a key that names none, is done.
func (a Avatars) Delete(ctx context.Context, owner kernel.OwnerID, key domain.FileKey) error {
	p, err := avatarPath(key)
	if err != nil {
		return nil
	}
	if err := a.Space.Delete(ctx, owner, p, nil); err != nil && !errors.Is(err, filesdomain.ErrNotFound) {
		return fmt.Errorf("identity/data: delete avatar: %w", err)
	}
	return nil
}
