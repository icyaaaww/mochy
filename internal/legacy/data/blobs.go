package data

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"strings"

	"github.com/mochyai/mochy/internal/blob"
	"github.com/mochyai/mochy/internal/legacy/app"
)

// attrsExt is the sidecar the old file store kept beside each object.
const attrsExt = ".attrs"

// DirBlobs reads the old file store (blob_url file://): each object is the
// file at its key under the root, with a sidecar of its attributes. Old
// keys are paths of plain names, which the store kept unescaped.
type DirBlobs struct{ Root string }

var _ app.V0Blobs = DirBlobs{}

func (d DirBlobs) path(key string) (string, error) {
	if blob.ValidKey(key) != nil || strings.HasSuffix(key, attrsExt) {
		return "", fmt.Errorf("legacy: blob key %q: %w", key, fs.ErrNotExist)
	}
	return filepath.Join(d.Root, filepath.FromSlash(key)), nil
}

func (d DirBlobs) Get(_ context.Context, key string) ([]byte, error) {
	p, err := d.path(key)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}

func (d DirBlobs) List(_ context.Context, prefix string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(d.Root, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() || strings.HasSuffix(p, attrsExt) {
			return err
		}
		rel, err := filepath.Rel(d.Root, p)
		if key := filepath.ToSlash(rel); err == nil && strings.HasPrefix(key, prefix) {
			out = append(out, key)
		}
		return err
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return out, err
}

// Bucket is an object store opened on the old blob_url (blob/s3): the old
// system wrote its objects without the digest a Store's own carry, so they
// are read as foreign objects.
type Bucket interface {
	GetForeign(ctx context.Context, key string) (io.ReadCloser, error)
	List(ctx context.Context, prefix string) iter.Seq2[blob.ListEntry, error]
}

// StoreBlobs reads the old object store (blob_url s3://) through a bucket
// opened on the same URL: the keys are the old ones.
type StoreBlobs struct{ Store Bucket }

var _ app.V0Blobs = StoreBlobs{}

func (s StoreBlobs) Get(ctx context.Context, key string) ([]byte, error) {
	r, err := s.Store.GetForeign(ctx, key)
	if errors.Is(err, blob.ErrNotFound) || errors.Is(err, blob.ErrInvalidKey) {
		return nil, fmt.Errorf("legacy: blob %q: %w", key, fs.ErrNotExist)
	}
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

func (s StoreBlobs) List(ctx context.Context, prefix string) ([]string, error) {
	var out []string
	for e, err := range s.Store.List(ctx, prefix) {
		if err != nil {
			return nil, err
		}
		out = append(out, e.Key)
	}
	return out, nil
}

// NoBlobs is an old deployment without a blob store: its messages hold
// every image inline, and any key names nothing.
type NoBlobs struct{}

var _ app.V0Blobs = NoBlobs{}

func (NoBlobs) Get(_ context.Context, key string) ([]byte, error) {
	return nil, fmt.Errorf("legacy: blob %q: no old blob store: %w", key, fs.ErrNotExist)
}

func (NoBlobs) List(context.Context, string) ([]string, error) { return nil, nil }
