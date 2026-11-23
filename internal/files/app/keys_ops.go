package app

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/blob"
	"github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// Presigned is a pending attachment and the signed PUT that fills it.
type Presigned struct {
	Key    string
	Signed Signed
}

// Presign declares one attachment and signs its PUT; it commits when its
// key is first used.
func (k *Keys) Presign(ctx context.Context, owner kernel.OwnerID, d domain.Declared) (Presigned, error) {
	up, err := NewBeginUpload(k.tx, k.bind, k.blobs, k.clock, k.cfg).Do(ctx,
		BeginRequest{Actor: domain.Actor{Owner: owner}, Use: domain.UseAttachment, Declared: d})
	if err != nil {
		return Presigned{}, err
	}
	key, err := k.keyOf(ctx, owner, up.ID)
	return Presigned{Key: key, Signed: up.Signed}, err
}

// PresignNamed reserves a named attachment for clients that presign without
// declaring size or SHA-256; it commits when its key is first used.
func (k *Keys) PresignNamed(ctx context.Context, owner kernel.OwnerID, dir, name, mediaType string) (Presigned, error) {
	return NewBeginUpload(k.tx, k.bind, k.blobs, k.clock, k.cfg).Named(ctx, owner, dir, name, mediaType)
}

// Upload stores a whole upload as a new committed attachment.
func (k *Keys) Upload(ctx context.Context, r UploadRequest) (ObjectMeta, error) {
	return NewUploadAttachment(k.tx, k.bind, k.blobs, k.clock, k.cfg).Do(ctx, r)
}

// PutImage creates an attachment keyed by the bytes' digest, so the same
// bytes of one owner are one object.
func (k *Keys) PutImage(ctx context.Context, owner kernel.OwnerID, mime string, r io.Reader) (string, error) {
	data, err := k.readBounded(r)
	if err != nil {
		return "", err
	}
	return k.put(ctx, owner, "image:"+domain.HashOf(data).String(), mime, data)
}

// Put stores model output media: the same idemKey of one owner is one
// object. The "loop:" namespace is the one stored keys already carry.
func (k *Keys) Put(ctx context.Context, owner kernel.OwnerID, idemKey, mime string, r io.Reader) (string, error) {
	data, err := k.readBounded(r)
	if err != nil {
		return "", err
	}
	return k.put(ctx, owner, "loop:"+idemKey, mime, data)
}

func (k *Keys) put(ctx context.Context, owner kernel.OwnerID, idem, mime string, data []byte) (string, error) {
	id, err := k.attached.Do(ctx, domain.Actor{Owner: owner}, idem, data, mime)
	if err != nil {
		return "", err
	}
	return k.keyOf(ctx, owner, id)
}

// Sign is a signed GET of the owner's attachment key, reused for most of
// its life; a key the owner may not use is ErrForbiddenKey.
func (k *Keys) Sign(ctx context.Context, owner kernel.OwnerID, key string) (Signed, error) {
	var s Signed
	err := k.committed(ctx, owner, key, func() (err error) {
		s, err = k.keyURL.Do(ctx, owner, key)
		return err
	})
	if err != nil {
		return Signed{}, forbidden(err)
	}
	return s, nil
}

// SignedURL is Sign's URL, good for KeyURLTTL and reused until 80% of it
// has passed, so every URL outlives one request.
func (k *Keys) SignedURL(ctx context.Context, owner kernel.OwnerID, key string, _ time.Duration) (string, error) {
	s, err := k.Sign(ctx, owner, key)
	return s.URL, err
}

// Allowed reports whether owner may name key in a message.
func (k *Keys) Allowed(ctx context.Context, owner kernel.OwnerID, key string) (bool, error) {
	_, err := k.access(ctx, owner, key)
	if refused(err) {
		return false, nil
	}
	return err == nil, err
}

// Read inlines the owner's image key; a key the owner may not use is
// ErrForbiddenKey.
func (k *Keys) Read(ctx context.Context, owner kernel.OwnerID, key string) ([]byte, string, error) {
	var data []byte
	var m ObjectMeta
	err := k.committed(ctx, owner, key, func() (err error) {
		data, m, err = k.bytes.Do(ctx, owner, key, MaxInlineBytes)
		return err
	})
	if err != nil {
		return nil, "", forbidden(err)
	}
	return data, m.MediaType, nil
}

// HistoryBytes is history's inline image (old ImageURLConverter with
// canSign false): nil when upstreams can fetch the signed URL.
func (k *Keys) HistoryBytes(ctx context.Context, owner kernel.OwnerID, key string) ([]byte, error) {
	if k.public {
		return nil, nil
	}
	data, _, err := k.Read(ctx, owner, key)
	return data, err
}

// Open reads an attachment key of the owner or else a path of the owner's
// cloud space.
func (k *Keys) Open(ctx context.Context, owner kernel.OwnerID, key string) (io.ReadCloser, ObjectMeta, error) {
	a := domain.Actor{Owner: owner}
	if domain.OwnsKey(owner, key) {
		m, err := k.access(ctx, owner, key)
		if err != nil {
			return nil, ObjectMeta{}, err
		}
		if m.ID != "" {
			m, rc, err := NewOpenObject(k.tx, k.bind, k.blobs, k.cfg).Do(ctx, a, m.ID, 0, WholeFile)
			return rc, m, err
		}
		rel := strings.TrimPrefix(key, domain.OwnerPrefix(owner))
		if p, perr := domain.ParsePath(rel); perr == nil {
			v, rc, rerr := NewReadEntry(k.tx, k.bind, k.blobs, k.cfg).Do(ctx, a, p, 0, WholeFile)
			if !errors.Is(rerr, domain.ErrNotFound) {
				return rc, ObjectMeta{Key: key, MediaType: v.MediaType, Size: v.Size}, rerr
			}
		}
		rc, info, err := openInfo(ctx, k.blobs, key, 0, blob.Whole.Length, k.cfg.policy.ReadDeadline)
		if err != nil {
			return nil, ObjectMeta{}, err
		}
		return rc, ObjectMeta{Key: key, MediaType: info.ContentType, Size: info.Size}, nil
	}
	p, err := domain.ParsePath(key)
	if err != nil {
		return nil, ObjectMeta{}, err
	}
	v, rc, err := NewReadEntry(k.tx, k.bind, k.blobs, k.cfg).Do(ctx, a, p, 0, WholeFile)
	return rc, ObjectMeta{MediaType: v.MediaType, Size: v.Size}, err
}
