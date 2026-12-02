package app

import (
	"context"
	"errors"
	"io"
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

// Read inlines the owner's image key at the model boundary, within
// MaxInlineBytes.
func (k *Keys) Read(ctx context.Context, owner kernel.OwnerID, key string) ([]byte, string, error) {
	return k.ReadBounded(ctx, owner, key, MaxInlineBytes)
}

// ReadBounded reads the owner's image key whole; one over limit bytes is
// domain.ErrTooLarge, refused from its recorded size before its bytes are
// read when it has one. A key the owner may not use is ErrForbiddenKey.
func (k *Keys) ReadBounded(ctx context.Context, owner kernel.OwnerID, key string, limit int64) ([]byte, string, error) {
	var data []byte
	var m ObjectMeta
	err := k.committed(ctx, owner, key, func() (err error) {
		data, m, err = k.bytes.Do(ctx, owner, key, limit)
		return err
	})
	if err != nil {
		return nil, "", forbidden(err)
	}
	return data, m.MediaType, nil
}

// HistoryInlineBudget bounds the raw image bytes one history response
// inlines (HistoryBytesBounded); the images past it show by signed URL.
const HistoryInlineBudget int64 = 8 << 20

// HistoryBytesBounded inlines an owner's image key for history responses when
// the deployment does not serve public signed URLs and the image fits within
// maxBytes, what is left of the response's HistoryInlineBudget (old
// ImageURLConverter with canSign false). It returns nil, nil on public
// deployments or when the image exceeds maxBytes so callers can fall back
// to a signed GET URL without reading oversized bytes into memory.
func (k *Keys) HistoryBytesBounded(ctx context.Context, owner kernel.OwnerID, key string, maxBytes int64) ([]byte, error) {
	if k.public || maxBytes <= 0 {
		return nil, nil
	}
	limit := min(maxBytes, int64(MaxInlineBytes))
	var data []byte
	err := k.committed(ctx, owner, key, func() error {
		var rerr error
		data, _, rerr = k.bytes.Do(ctx, owner, key, limit)
		return rerr
	})
	if errors.Is(err, domain.ErrTooLarge) {
		return nil, nil
	}
	if err != nil {
		return nil, forbidden(err)
	}
	return data, nil
}

// Stat is the size and media type of the owner's attachment key without
// reading it whole: a recorded object's from its row, an unrecorded legacy
// key's from its blob, sniffed from the blob's first bytes when the blob
// names no type.
func (k *Keys) Stat(ctx context.Context, owner kernel.OwnerID, key string) (ObjectMeta, error) {
	m, err := k.access(ctx, owner, key)
	if err != nil {
		return ObjectMeta{}, forbidden(err)
	}
	if m.ID != "" {
		return m, nil
	}
	info, err := k.blobs.Stat(ctx, key)
	if err != nil {
		return ObjectMeta{}, err
	}
	m = ObjectMeta{Key: key, MediaType: info.ContentType, Size: info.Size}
	if m.MediaType == "" {
		m.MediaType, err = k.sniff(ctx, key)
	}
	return m, err
}

// sniffBytes is as much of a blob as kernel.SniffImage needs.
const sniffBytes = 512

// sniff is the image media type key's first bytes name, empty for none.
func (k *Keys) sniff(ctx context.Context, key string) (string, error) {
	rc, err := open(ctx, k.blobs, key, 0, blob.Whole.Length, k.cfg.policy.ReadDeadline)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	head, err := io.ReadAll(io.LimitReader(rc, sniffBytes))
	if err != nil {
		return "", err
	}
	return kernel.SniffImage(head), nil
}
