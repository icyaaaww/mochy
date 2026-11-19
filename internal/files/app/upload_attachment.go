package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/mochyai/mochy/internal/files/domain"
)

// UploadKind is what a user upload is for.
type UploadKind int

const (
	// UploadFile is a chat attachment of any type.
	UploadFile UploadKind = iota
	// UploadImage is a chat image: png, jpeg, webp or gif only.
	UploadImage
)

// UploadRequest is one user upload through the server. An empty MediaType
// is detected from the bytes. Dir and Filename name the attachment's key
// (domain.NamedKey).
type UploadRequest struct {
	Actor     domain.Actor
	Kind      UploadKind
	Dir       string
	Filename  string
	MediaType string
	Data      []byte
}

// UploadAttachment stores a user's upload as a committed attachment under
// domain.NamedKey. Like every server write it lands the Pending row and
// its reclaim item first, then the blob (D-files-19). The unique
// (owner, key) row reserves the name: the same bytes under it are the
// attachment already there, and other bytes step aside to
// <dir>/<id>/<name>, so blobs are never overwritten.
type UploadAttachment struct {
	tx    txRepos
	blobs Blobs
	clock Clock
	cfg   Config
}

func NewUploadAttachment(t Transactor, bind Binder, b Blobs, c Clock, cfg Config) *UploadAttachment {
	return &UploadAttachment{tx: txRepos{t, bind}, blobs: b, clock: c, cfg: cfg}
}

func (u *UploadAttachment) Do(ctx context.Context, r UploadRequest) (ObjectMeta, error) {
	mt := r.MediaType
	if mt == "" && r.Kind == UploadFile {
		mt = http.DetectContentType(r.Data)
	}
	if r.Kind == UploadImage {
		var ok bool
		if mt, ok = domain.ImageMediaType(mt); !ok {
			return ObjectMeta{}, fmt.Errorf("%w: %q", domain.ErrMediaUnsupported, r.MediaType)
		}
	}
	d := domain.Declared{Size: int64(len(r.Data)), Hash: domain.HashOf(r.Data), MediaType: mt}
	o, err := domain.NewNamedAttachment(r.Actor.Owner, r.Dir, r.Filename, d, u.clock.Now(), u.cfg.limits)
	if err != nil {
		return ObjectMeta{}, err
	}
	o, v, err := u.reserve(ctx, o)
	if err != nil || o.State() != domain.Pending {
		return metaOf(o), err
	}
	obs, err := putBytes(ctx, u.blobs, o, r.Data)
	if err != nil {
		return ObjectMeta{}, err
	}
	err = commitAttachment(ctx, u.tx, o, v, *obs, u.clock)
	if errors.Is(err, domain.ErrVersionConflict) {
		// A concurrent upload of the same bytes committed this row first.
		got, _, err := u.byKey(ctx, o)
		if err == nil && !got.Live() {
			err = fmt.Errorf("%w: key %s is %s", domain.ErrObjectExpired, o.Key(), got.State())
		}
		return metaOf(got), err
	}
	return metaOf(o), err
}

// reserve inserts o as pending with its reclaim item. When o's key is
// taken, the row there is returned if it holds the same bytes and is not
// expired; otherwise o steps aside to its own ID's key, which is free.
func (u *UploadAttachment) reserve(ctx context.Context, o domain.Object) (domain.Object, Version, error) {
	err := u.tx.do(ctx, func(s Store) error { return u.cfg.newPending(s, o, "") })
	if !errors.Is(err, domain.ErrVersionConflict) {
		return o, firstVersion, err
	}
	got, v, err := u.byKey(ctx, o)
	switch {
	case err == nil && got.Declared().Hash == o.Declared().Hash && (got.Live() || got.State() == domain.Pending):
		return got, v, nil
	case err != nil && !errors.Is(err, domain.ErrNotFound):
		return domain.Object{}, 0, err
	}
	o.StepAside()
	err = u.tx.do(ctx, func(s Store) error { return u.cfg.newPending(s, o, "") })
	return o, firstVersion, err
}

func (u *UploadAttachment) byKey(ctx context.Context, o domain.Object) (got domain.Object, v Version, err error) {
	err = u.tx.do(ctx, func(s Store) error {
		got, v, err = s.ObjectByKey(o.Owner(), o.Key())
		return err
	})
	return got, v, err
}
