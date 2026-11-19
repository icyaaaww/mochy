package localfs

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/mochyai/mochy/internal/blob"
)

// Put writes r to a temp file while counting and hashing it, and links the
// file to the key's name only when both match the declaration.
func (s *Store) Put(ctx context.Context, key string, r io.Reader, o blob.PutOpts) (blob.Info, error) {
	return s.put(ctx, key, r, o, false)
}

func (s *Store) put(ctx context.Context, key string, r io.Reader, o blob.PutOpts, unmeasured bool) (blob.Info, error) {
	if unmeasured {
		o.Size = blob.MaxPutSize
	}
	name, err := keyPath(key)
	if err != nil {
		return blob.Info{}, err
	}
	if err := ctx.Err(); err != nil {
		return blob.Info{}, err
	}
	header, err := encodeHeader(o)
	if err != nil {
		return blob.Info{}, err
	}
	if o.Size < 0 {
		return blob.Info{}, fmt.Errorf("%w: negative size %d", blob.ErrMismatch, o.Size)
	}
	tmp, err := s.writeTemp(ctx, header, r, &o, unmeasured)
	if err != nil {
		return blob.Info{}, err
	}
	defer s.root.Remove(tmp)
	if err := s.link(tmp, name); err != nil {
		return blob.Info{}, err
	}
	return blob.Info{Key: key, Size: o.Size, ContentType: o.ContentType, SHA256: o.SHA256}, nil
}

// writeTemp writes header and body to a new synced temp file and returns its
// name; on any failure the file is gone.
func (s *Store) writeTemp(ctx context.Context, header []byte, r io.Reader, o *blob.PutOpts, unmeasured bool) (_ string, err error) {
	var id [16]byte
	rand.Read(id[:])
	name := tmpDir + "/" + hex.EncodeToString(id[:])
	f, err := s.root.OpenFile(name, osCreateExcl, 0o600)
	if err != nil {
		return "", fmt.Errorf("localfs: create temp: %w", err)
	}
	defer func() {
		if cerr := f.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("localfs: close temp: %w", cerr)
		}
		if err != nil {
			s.root.Remove(name)
		}
	}()
	if _, err := f.Write(header); err != nil {
		return "", fmt.Errorf("localfs: write temp: %w", err)
	}
	h := sha256.New()
	// One byte past the declared size is read so an oversized body is caught.
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(ctxReader{ctx, r}, o.Size+1))
	if err != nil {
		return "", fmt.Errorf("localfs: write temp: %w", err)
	}
	if unmeasured && n <= o.Size {
		o.Size, o.SHA256 = n, blob.SHA256(h.Sum(nil))
		header, err = encodeHeader(*o)
		if err != nil {
			return "", err
		}
		if _, err := f.WriteAt(header, 0); err != nil {
			return "", err
		}
	}
	if n != o.Size || blob.SHA256(h.Sum(nil)) != o.SHA256 {
		return "", fmt.Errorf("%w: got %d bytes", blob.ErrMismatch, n)
	}
	if err := f.Sync(); err != nil {
		return "", fmt.Errorf("localfs: sync temp: %w", err)
	}
	return name, nil
}

// link creates name as a hard link to tmp, creating missing parents, and
// syncs every directory whose entries it changed.
func (s *Store) link(tmp, name string) error {
	dir := path.Dir(name)
	created, err := s.mkdirs(dir)
	if err != nil {
		return err
	}
	if err := s.root.Link(tmp, name); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return blob.ErrExists
		}
		return fmt.Errorf("localfs: link: %w", err)
	}
	if err := s.syncDir(dir); err != nil {
		return err
	}
	for _, d := range created {
		if err := s.syncDir(path.Dir(d)); err != nil {
			return err
		}
	}
	return nil
}

// mkdirs creates the missing directories of dir below obj/ and returns those
// it created, deepest first.
func (s *Store) mkdirs(dir string) ([]string, error) {
	var created []string
	cur := objDir
	for seg := range strings.SplitSeq(strings.TrimPrefix(dir, objDir), "/") {
		if seg == "" {
			continue
		}
		cur += "/" + seg
		err := s.root.Mkdir(cur, 0o700)
		switch {
		case err == nil:
			created = append([]string{cur}, created...)
		case !errors.Is(err, fs.ErrExist):
			return nil, fmt.Errorf("localfs: create directory: %w", err)
		}
	}
	return created, nil
}

// writeSynced writes b to a new file and syncs it.
func (s *Store) writeSynced(name string, b []byte) error {
	f, err := s.root.OpenFile(name, osCreateExcl, 0o600)
	if err != nil {
		return fmt.Errorf("localfs: create %s: %w", name, err)
	}
	_, werr := f.Write(b)
	return errors.Join(werr, f.Sync(), f.Close())
}

const osCreateExcl = os.O_CREATE | os.O_EXCL | os.O_WRONLY

// ctxReader stops a copy once ctx is done.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
