package execenv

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
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type commitCheckKey struct{}

// WithCommitCheck returns ctx carrying check: a RootFS write made under the
// returned ctx hands check, under the write lock, the step that puts the
// file in place; check runs it only when the write may land, and holds
// whatever must not interleave with it for as long as it runs.
func WithCommitCheck(ctx context.Context, check func(ctx context.Context, publish func() error) error) context.Context {
	return context.WithValue(ctx, commitCheckKey{}, check)
}

// commitAround runs publish under ctx's commit check, or alone without one.
func commitAround(ctx context.Context, publish func() error) error {
	if check, ok := ctx.Value(commitCheckKey{}).(func(context.Context, func() error) error); ok && check != nil {
		return check(ctx, publish)
	}
	return publish()
}

// RootFS is an os.Root-confined execenv.FS rooted at a single host directory.
// It rejects paths escaping the root (including symlinks targeting outside the
// root), versions regular files by their SHA-256 hex digest, and commits writes
// atomically through a synced temporary file in the target directory.
type RootFS struct {
	rootDir string
	mu      sync.Mutex
}

var _ FS = (*RootFS)(nil)

// NewRootFS returns a confined host FS rooted at dir. The directory is not
// created until the first write that creates a file.
func NewRootFS(dir string) (*RootFS, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("execenv: root directory is required")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("execenv: root %q: %w", dir, err)
	}
	return &RootFS{rootDir: filepath.Clean(abs)}, nil
}

// NewRootWorld returns an FS-only execenv.World confined to host directory dir.
// Process operations return ErrUnsupported and Ref returns the zero Ref.
func NewRootWorld(dir string) (World, error) {
	fsys, err := NewRootFS(dir)
	if err != nil {
		return nil, err
	}
	return &rootWorld{fs: fsys}, nil
}

type rootWorld struct{ fs *RootFS }

func (w *rootWorld) Capabilities() Capabilities { return Capabilities{FS: true, Process: false} }
func (w *rootWorld) FS() FS                     { return w.fs }
func (w *rootWorld) Process() Process           { return unsupportedProcess{} }
func (w *rootWorld) Ref() Ref                   { return Ref{} }

// Resolve normalizes p and confines it to the root directory, returning
// ErrOutsideRoot for any path outside the root.
func (f *RootFS) Resolve(ctx context.Context, p string) (Target, error) {
	if err := ctx.Err(); err != nil {
		return Target{}, err
	}
	if strings.ContainsRune(p, 0) {
		return Target{}, fmt.Errorf("%w: invalid path %q", ErrOutsideRoot, p)
	}
	if p == "" || p == "." {
		return Target{Path: f.rootDir, DisplayPath: "."}, nil
	}
	var rel string
	if filepath.IsAbs(p) {
		clean := filepath.Clean(p)
		r, err := filepath.Rel(f.rootDir, clean)
		if err != nil || (r != "." && !filepath.IsLocal(r)) {
			return Target{}, fmt.Errorf("%w: %s", ErrOutsideRoot, p)
		}
		rel = r
	} else {
		clean := filepath.Clean(p)
		if clean != "." && !filepath.IsLocal(clean) {
			return Target{}, fmt.Errorf("%w: %s", ErrOutsideRoot, p)
		}
		rel = clean
	}
	full := f.rootDir
	if rel != "." {
		full = filepath.Join(f.rootDir, rel)
	}
	return Target{Path: full, DisplayPath: filepath.ToSlash(rel)}, nil
}

func (f *RootFS) relOf(t Target) (string, error) {
	if t.Path == "" || strings.ContainsRune(t.Path, 0) {
		return "", fmt.Errorf("%w: empty target path", ErrOutsideRoot)
	}
	clean := filepath.Clean(t.Path)
	rel, err := filepath.Rel(f.rootDir, clean)
	if err != nil || (rel != "." && !filepath.IsLocal(rel)) {
		return "", fmt.Errorf("%w: %s", ErrOutsideRoot, t.Path)
	}
	return filepath.ToSlash(rel), nil
}

func (f *RootFS) openRoot(create bool) (*os.Root, error) {
	if create {
		if err := os.MkdirAll(f.rootDir, 0o700); err != nil {
			return nil, fmt.Errorf("execenv: create root %s: %w", f.rootDir, err)
		}
	}
	return os.OpenRoot(f.rootDir)
}

func mapRootErr(err error) error {
	if err != nil && strings.Contains(err.Error(), "escapes from parent") {
		return fmt.Errorf("%w: %w", ErrOutsideRoot, err)
	}
	return err
}

func rootVersionOf(b []byte) Version {
	sum := sha256.Sum256(b)
	return Version(hex.EncodeToString(sum[:]))
}

func hashRootFile(root *os.Root, rel string) (Version, error) {
	file, err := root.Open(rel)
	if err != nil {
		return "", mapRootErr(err)
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("%s: not a regular file", rel)
	}
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return "", err
	}
	return Version(hex.EncodeToString(h.Sum(nil))), nil
}

func (f *RootFS) Stat(ctx context.Context, t Target) (Info, error) {
	if err := ctx.Err(); err != nil {
		return Info{}, err
	}
	rel, err := f.relOf(t)
	if err != nil {
		return Info{}, err
	}
	root, err := f.openRoot(false)
	if err != nil {
		return Info{}, err
	}
	defer root.Close()
	fi, err := root.Stat(rel)
	if err != nil {
		return Info{}, mapRootErr(err)
	}
	info := Info{Name: fi.Name(), Size: fi.Size(), Mode: fi.Mode(), ModTime: fi.ModTime(), IsDir: fi.IsDir()}
	if fi.Mode().IsRegular() {
		v, err := hashRootFile(root, rel)
		if err != nil {
			return Info{}, err
		}
		info.Version = v
	}
	return info, nil
}

const rootReadChunk = 128 << 10

func (f *RootFS) Read(ctx context.Context, t Target, off, max int64) ([]byte, Version, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if off < 0 || max <= 0 {
		return nil, "", fmt.Errorf("execenv: read off %d max %d", off, max)
	}
	rel, err := f.relOf(t)
	if err != nil {
		return nil, "", err
	}
	root, err := f.openRoot(false)
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	file, err := root.Open(rel)
	if err != nil {
		return nil, "", mapRootErr(err)
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil {
		return nil, "", err
	}
	if st.IsDir() {
		return nil, "", fmt.Errorf("%s: is a directory", rel)
	}
	if !st.Mode().IsRegular() {
		return nil, "", fmt.Errorf("%s: not a regular file", rel)
	}
	b, err := io.ReadAll(file)
	if err != nil {
		return nil, "", err
	}
	v := rootVersionOf(b)
	off = min(off, int64(len(b)))
	n := min(max, rootReadChunk, int64(len(b))-off)
	return b[off : off+n], v, nil
}

// walkRootParents verifies every parent segment of rel is a real directory
// (never a symlink), creating missing directories when create is true.
func walkRootParents(root *os.Root, rel string, create bool) error {
	dir := path.Dir(rel)
	if dir == "." || dir == "" {
		return nil
	}
	var cur string
	for part := range strings.SplitSeq(dir, "/") {
		cur = path.Join(cur, part)
		info, err := root.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			if !create {
				return fs.ErrNotExist
			}
			if mkErr := root.Mkdir(cur, 0o755); mkErr == nil {
				continue
			} else if !errors.Is(mkErr, fs.ErrExist) {
				return mapRootErr(mkErr)
			}
			if info, err = root.Lstat(cur); err != nil {
				return mapRootErr(err)
			}
		} else if err != nil {
			return mapRootErr(err)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink parent %s", ErrOutsideRoot, cur)
		}
		if !info.IsDir() {
			return fmt.Errorf("%s: not a directory", cur)
		}
	}
	return nil
}

func writeRootTemp(root *os.Root, dir string, data []byte) (_ string, err error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	name := ".tmp-" + hex.EncodeToString(id[:])
	if dir != "." && dir != "" {
		name = path.Join(dir, name)
	}
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", mapRootErr(err)
	}
	defer func() {
		if cerr := file.Close(); err == nil && cerr != nil {
			err = cerr
		}
		if err != nil {
			_ = root.Remove(name) // best-effort cleanup of failed temp file
		}
	}()
	if _, err := file.Write(data); err != nil {
		return "", err
	}
	if err := file.Sync(); err != nil {
		return "", err
	}
	return name, nil
}

func (f *RootFS) Write(ctx context.Context, t Target, data []byte, g Guard) (Version, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	rel, err := f.relOf(t)
	if err != nil {
		return "", err
	}
	if rel == "." {
		return "", fmt.Errorf("%w: cannot write root directory", ErrOutsideRoot)
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	_, requireVersion := g.Version()
	root, err := f.openRoot(!requireVersion)
	if err != nil {
		if requireVersion && errors.Is(err, fs.ErrNotExist) {
			return "", ErrVersionConflict
		}
		return "", err
	}
	defer root.Close()
	if err := walkRootParents(root, rel, !requireVersion); err != nil {
		if requireVersion && errors.Is(err, fs.ErrNotExist) {
			return "", ErrVersionConflict
		}
		return "", err
	}

	var (
		exists bool
		cur    Version
	)
	info, err := root.Lstat(rel)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		exists = false
	case err != nil:
		return "", mapRootErr(err)
	case info.Mode()&fs.ModeSymlink != 0:
		return "", fmt.Errorf("%w: refusing write through symlink %s", ErrOutsideRoot, rel)
	case !info.Mode().IsRegular():
		return "", fmt.Errorf("%s: not a regular file", rel)
	default:
		exists = true
		cur, err = hashRootFile(root, rel)
		if err != nil {
			return "", err
		}
	}
	if err := g.Check(exists, cur); err != nil {
		return "", err
	}
	tmp, err := writeRootTemp(root, path.Dir(rel), data)
	if err != nil {
		return "", err
	}
	publish := func() error {
		if g != CreateIfAbsent() {
			return mapRootErr(root.Rename(tmp, rel))
		}
		linkErr := root.Link(tmp, rel)
		rmErr := root.Remove(tmp)
		switch {
		case errors.Is(linkErr, fs.ErrExist):
			return ErrVersionConflict
		case linkErr != nil:
			return mapRootErr(linkErr)
		}
		return rmErr
	}
	if err := commitAround(ctx, publish); err != nil {
		_ = root.Remove(tmp) // best-effort cleanup of a temp file the write did not publish
		return "", err
	}
	return rootVersionOf(data), nil
}

func (f *RootFS) Remove(ctx context.Context, t Target, g Guard) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	rel, err := f.relOf(t)
	if err != nil {
		return err
	}
	if rel == "." {
		return fmt.Errorf("%w: cannot remove root directory", ErrOutsideRoot)
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	root, err := f.openRoot(false)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			if gerr := g.Check(false, ""); gerr != nil {
				return gerr
			}
		}
		return err
	}
	defer root.Close()

	info, err := root.Lstat(rel)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if gerr := g.Check(false, ""); gerr != nil {
			return gerr
		}
		return err
	case err != nil:
		return mapRootErr(err)
	case info.IsDir() || info.Mode()&fs.ModeSymlink != 0:
		if g != Any() {
			return ErrVersionConflict
		}
	default:
		cur, err := hashRootFile(root, rel)
		if err != nil {
			return err
		}
		if err := g.Check(true, cur); err != nil {
			return err
		}
	}
	return mapRootErr(root.Remove(rel))
}

func (f *RootFS) ReadDir(ctx context.Context, t Target) ([]Info, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rel, err := f.relOf(t)
	if err != nil {
		return nil, err
	}
	root, err := f.openRoot(false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir, err := root.Open(rel)
	if err != nil {
		return nil, mapRootErr(err)
	}
	defer dir.Close()
	ents, err := dir.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	out := make([]Info, 0, len(ents))
	for _, e := range ents {
		fi, err := e.Info()
		if err != nil {
			return nil, err
		}
		out = append(out, Info{Name: fi.Name(), Size: fi.Size(), Mode: fi.Mode(), ModTime: fi.ModTime(), IsDir: fi.IsDir()})
	}
	slices.SortFunc(out, func(a, b Info) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

type unsupportedProcess struct{}

func (unsupportedProcess) Start(context.Context, StartKey, Cmd) error { return ErrUnsupported }
func (unsupportedProcess) Read(context.Context, StartKey, int64, int) (Chunk, error) {
	return Chunk{}, ErrUnsupported
}
func (unsupportedProcess) Wait(context.Context, StartKey) (Exit, error) {
	return Exit{}, ErrUnsupported
}
func (unsupportedProcess) Kill(context.Context, StartKey, time.Duration) error {
	return ErrUnsupported
}
func (unsupportedProcess) Release(context.Context, StartKey) error       { return ErrUnsupported }
func (unsupportedProcess) Write(context.Context, StartKey, []byte) error { return ErrUnsupported }
func (unsupportedProcess) Interrupt(context.Context, StartKey) error     { return ErrUnsupported }
