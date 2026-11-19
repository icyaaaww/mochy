package app

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/mochyai/mochy/internal/blob"
	"github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// CheckAttachments verifies the attachments a user message references.
// Every entry point that accepts a message calls it. Only committed
// attachments qualify: entry objects are reclaimed once replaced, history
// is permanent.
type CheckAttachments struct{ tx txRepos }

func NewCheckAttachments(t Transactor, bind Binder) *CheckAttachments {
	return &CheckAttachments{tx: txRepos{t, bind}}
}

// Do returns the metadata in the order of ids.
func (u *CheckAttachments) Do(ctx context.Context, owner kernel.OwnerID, ids []domain.ObjectID) ([]ObjectMeta, error) {
	var objs []domain.Object
	err := u.tx.do(ctx, func(s Store) (err error) {
		objs, err = s.Objects(owner, ids)
		return err
	})
	if err != nil {
		return nil, err
	}
	byID := make(map[domain.ObjectID]domain.Object, len(objs))
	for _, o := range objs {
		byID[o.ID()] = o
	}
	out := make([]ObjectMeta, len(ids))
	for i, id := range ids {
		o, ok := byID[id]
		switch {
		case !ok || o.Owner() != owner:
			return nil, fmt.Errorf("%w: object %s", domain.ErrNotFound, id)
		case o.Use() != domain.UseAttachment:
			return nil, fmt.Errorf("%w: object %s is not an attachment", domain.ErrObjectMisbound, id)
		case o.State() != domain.Committed:
			return nil, fmt.Errorf("%w: object %s is %s", domain.ErrObjectNotReady, id, o.State())
		}
		out[i] = metaOf(o)
	}
	return out, nil
}

// OpenObject streams a span of a live object.
type OpenObject struct {
	tx    txRepos
	blobs Blobs
	cfg   Config
}

func NewOpenObject(t Transactor, bind Binder, b Blobs, cfg Config) *OpenObject {
	return &OpenObject{tx: txRepos{t, bind}, blobs: b, cfg: cfg}
}

func (u *OpenObject) Do(ctx context.Context, a domain.Actor, id domain.ObjectID, offset, length int64) (ObjectMeta, io.ReadCloser, error) {
	o, err := readableObject(ctx, u.tx, u.cfg, a, id)
	if err != nil {
		return ObjectMeta{}, nil, err
	}
	rc, err := open(ctx, u.blobs, o.Key(), offset, length, u.cfg.policy.ReadDeadline)
	if err != nil {
		return ObjectMeta{}, nil, err
	}
	return metaOf(o), rc, nil
}

// ObjectURL signs a download of a live object.
type ObjectURL struct {
	tx    txRepos
	blobs Blobs
	cfg   Config
}

func NewObjectURL(t Transactor, bind Binder, b Blobs, cfg Config) *ObjectURL {
	return &ObjectURL{tx: txRepos{t, bind}, blobs: b, cfg: cfg}
}

func (u *ObjectURL) Do(ctx context.Context, a domain.Actor, id domain.ObjectID) (Signed, ObjectMeta, error) {
	o, err := readableObject(ctx, u.tx, u.cfg, a, id)
	if err != nil {
		return Signed{}, ObjectMeta{}, err
	}
	s, err := u.blobs.SignedURL(ctx, o.Key(), blob.SignOpts{Method: http.MethodGet, TTL: u.cfg.policy.SignGetTTL})
	if err != nil {
		return Signed{}, ObjectMeta{}, err
	}
	return s, metaOf(o), nil
}

func readableObject(ctx context.Context, at txRepos, cfg Config, a domain.Actor, id domain.ObjectID) (domain.Object, error) {
	var o domain.Object
	err := at.do(ctx, func(s Store) (err error) {
		o, _, err = s.Object(a.Owner, id)
		return err
	})
	if err != nil {
		return domain.Object{}, err
	}
	return o, o.Readable(a, cfg.grants)
}
