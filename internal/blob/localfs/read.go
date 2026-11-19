package localfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	"strings"

	"github.com/mochyai/mochy/internal/blob"
)

// open opens key's object file and reads its header. The caller closes f.
func (s *Store) open(key string) (f *os.File, info blob.Info, err error) {
	name, err := keyPath(key)
	if err != nil {
		return nil, blob.Info{}, err
	}
	f, err = s.root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, blob.Info{}, blob.ErrNotFound
	}
	if err != nil {
		return nil, blob.Info{}, fmt.Errorf("localfs: open %q: %w", key, err)
	}
	st, err := f.Stat()
	if err == nil {
		info, err = readHeader(f, key, st.Size())
	}
	if err != nil {
		f.Close()
		return nil, blob.Info{}, err
	}
	return f, info, nil
}

type sectionFile struct {
	*io.SectionReader
	io.Closer
}

// Get reads from an open handle, so a concurrent Delete does not cut it off.
func (s *Store) Get(_ context.Context, key string, opts blob.GetOpts) (io.ReadCloser, blob.Info, error) {
	f, info, err := s.open(key)
	if err != nil {
		return nil, blob.Info{}, err
	}
	off, n, err := blob.Span(info.Size, opts)
	if err != nil {
		f.Close()
		return nil, blob.Info{}, err
	}
	return sectionFile{io.NewSectionReader(f, headerLen+off, n), f}, info, nil
}

func (s *Store) Stat(_ context.Context, key string) (blob.Info, error) {
	f, info, err := s.open(key)
	if err != nil {
		return blob.Info{}, err
	}
	f.Close()
	return info, nil
}

// Delete removes the name only; empty directories stay, so a concurrent Put
// never loses the directory it is linking into.
func (s *Store) Delete(_ context.Context, key string) error {
	name, err := keyPath(key)
	if err != nil {
		return err
	}
	if err := s.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("localfs: delete %q: %w", key, err)
	}
	return nil
}

// List walks only the directory named by the prefix's complete segments.
func (s *Store) List(ctx context.Context, prefix string) iter.Seq2[blob.ListEntry, error] {
	return func(yield func(blob.ListEntry, error) bool) {
		start, ok := dirPath(prefix)
		if !ok {
			return
		}
		err := fs.WalkDir(s.root.FS(), start, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if p == start && errors.Is(err, fs.ErrNotExist) {
					return fs.SkipAll
				}
				if errors.Is(err, fs.ErrNotExist) {
					return nil // removed during the walk
				}
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			key, ok := keyOf(p)
			if !ok || !strings.HasPrefix(key, prefix) {
				return nil
			}
			// DirEntry.Info can resolve the full path and hit the OS path limit.
			fi, err := s.root.Lstat(p)
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if !yield(blob.ListEntry{Key: key, Size: fi.Size() - headerLen}, nil) {
				return fs.SkipAll
			}
			return nil
		})
		if err != nil {
			yield(blob.ListEntry{}, fmt.Errorf("localfs: list %q: %w", prefix, err))
		}
	}
}
