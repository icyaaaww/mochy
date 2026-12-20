package execenv

import (
	"bytes"
	"context"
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

	"github.com/mochyai/mochy/internal/kernel"
)

type commitCheckKey struct{}

// WithCommitCheck returns ctx carrying check: a RootFS write made under the
// returned ctx hands check, under the write lock, the step that puts the
// file in place; check runs it only when the write may land, and holds
// whatever must not interleave with it for as long as it runs.
func WithCommitCheck(ctx context.Context, check func(ctx context.Context, publish func() error) error) context.Context {
	return context.WithValue(ctx, commitCheckKey{}, check)
}

// CommitAround runs publish under ctx's commit check, or alone without one.
func CommitAround(ctx context.Context, publish func() error) error {
	if check, ok := ctx.Value(commitCheckKey{}).(func(context.Context, func() error) error); ok && check != nil {
		return check(ctx, publish)
	}
	return publish()
}

// RootFS is an os.Root-confined execenv.FS rooted at a single host directory.
// It rejects paths escaping the root (including symlinks targeting outside the
// root), versions regular files up to 256 KiB by their SHA-256 hex digest and
// larger regular files by stat metadata, and commits writes atomically through
// a synced temporary file in the target directory.
type RootFS struct {
	rootDir          string
	mu               sync.Mutex
	beforeSecondStat func() // test hook invoked between bounded Read and post-read fstat
}

var (
	_ FS      = (*RootFS)(nil)
	_ Renamer = (*RootFS)(nil)
)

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

// contentHashMax is the size ceiling for SHA-256 content versions in RootFS.
// Regular files up to 256 KiB are hashed in full; larger files use O(1) stat
// metadata ("m:...") so Stat, guards, and sought Reads never scan the whole file.
const contentHashMax = 256 << 10

func rootVersionOf(b []byte) Version {
	sum := sha256.Sum256(b)
	return Version(hex.EncodeToString(sum[:]))
}

// rootHashRead streams r once, computing the full SHA-256 Version while
// capturing at most n bytes starting at off (none when n <= 0). If the stream
// grows past contentHashMax mid-read, it returns ErrVersionConflict rather than
// scanning an unbounded file.
func rootHashRead(ctx context.Context, r io.Reader, off, n int64) ([]byte, Version, error) {
	h := sha256.New()
	var part bytes.Buffer
	pos := int64(0)
	buf := make([]byte, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		k, err := r.Read(buf)
		if k > 0 {
			b := buf[:k]
			h.Write(b)
			if n > 0 {
				wantRem := n - int64(part.Len())
				if wantRem > 0 && (pos >= off || int64(k) > off-pos) {
					lo := max(off-pos, 0)
					take := min(int64(k)-lo, wantRem)
					part.Write(b[lo : lo+take])
				}
			}
			pos += int64(k)
			if pos > contentHashMax {
				return nil, "", fmt.Errorf("%w: file grew past content hash threshold while read", ErrVersionConflict)
			}
		}
		if errors.Is(err, io.EOF) {
			return part.Bytes(), Version(hex.EncodeToString(h.Sum(nil))), nil
		}
		if err != nil {
			return nil, "", err
		}
	}
}

// readRootBounded reads up to n bytes from r in 64 KiB steps, checking ctx.Err()
// between steps and capping initial preallocation so a truncated or canceled
// read does not over-allocate.
func readRootBounded(ctx context.Context, r io.Reader, n int64) ([]byte, error) {
	const step = 64 << 10
	var out bytes.Buffer
	out.Grow(int(min(n, step)))
	buf := make([]byte, min(n, step))
	var got int64
	for got < n {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		chunk := buf[:min(int64(len(buf)), n-got)]
		k, err := r.Read(chunk)
		if k > 0 {
			out.Write(chunk[:k])
			got += int64(k)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	return out.Bytes(), nil
}

func rootFileVersion(ctx context.Context, root *os.Root, rel string) (Version, error) {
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
	if st.Size() > contentHashMax {
		return rootMetaVersion(st), nil
	}
	_, v, err := rootHashRead(ctx, file, 0, 0)
	return v, err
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
		if fi.Size() > contentHashMax {
			info.Version = rootMetaVersion(fi)
		} else {
			v, err := rootFileVersion(ctx, root, rel)
			if err != nil {
				return Info{}, err
			}
			info.Version = v
		}
	}
	return info, nil
}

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
	if st.Size() <= contentHashMax {
		return rootHashRead(ctx, file, off, max)
	}
	v1 := rootMetaVersion(st)
	if off >= st.Size() {
		return nil, v1, nil
	}
	if _, err := file.Seek(off, io.SeekStart); err != nil {
		return nil, "", err
	}
	want := min(max, st.Size()-off)
	data, err := readRootBounded(ctx, file, want)
	if err != nil {
		return nil, "", err
	}
	if f.beforeSecondStat != nil {
		f.beforeSecondStat()
	}
	st2, err := file.Stat()
	if err != nil {
		return nil, "", err
	}
	if rootMetaVersion(st2) != v1 || int64(len(data)) != want {
		return nil, "", fmt.Errorf("%w: %s changed while it was read", ErrVersionConflict, rel)
	}
	return data, v1, nil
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

func writeRootTemp(root *os.Root, dir string, data []byte) (name string, file *os.File, err error) {
	name = ".tmp-" + kernel.RandomHex(16)
	if dir != "." && dir != "" {
		name = path.Join(dir, name)
	}
	file, err = root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", nil, mapRootErr(err)
	}
	defer func() {
		if err != nil {
			_ = file.Close()
			_ = root.Remove(name) // best-effort cleanup of failed temp file
		}
	}()
	if _, err = file.Write(data); err != nil {
		return "", nil, err
	}
	if err = file.Sync(); err != nil {
		return "", nil, err
	}
	return name, file, nil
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
		if info.Size() > contentHashMax {
			cur = rootMetaVersion(info)
		} else {
			cur, err = rootFileVersion(ctx, root, rel)
			if err != nil {
				return "", err
			}
		}
	}
	if err := g.Check(exists, cur); err != nil {
		return "", err
	}
	tmp, tmpFile, err := writeRootTemp(root, path.Dir(rel), data)
	if err != nil {
		return "", err
	}
	isLarge := int64(len(data)) > contentHashMax
	var prePublishVer Version
	if !rootStatAfterPublish {
		if isLarge {
			fi, statErr := tmpFile.Stat()
			if statErr != nil {
				_ = tmpFile.Close()
				_ = root.Remove(tmp) // best-effort cleanup of unpublished temp file
				return "", statErr
			}
			prePublishVer = rootMetaVersion(fi)
		}
		if cerr := tmpFile.Close(); cerr != nil {
			_ = root.Remove(tmp) // best-effort cleanup of unpublished temp file
			return "", cerr
		}
		tmpFile = nil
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
	if err := CommitAround(ctx, publish); err != nil {
		if tmpFile != nil {
			_ = tmpFile.Close()
		}
		_ = root.Remove(tmp) // best-effort cleanup of a temp file the write did not publish
		return "", err
	}
	if tmpFile != nil {
		if isLarge {
			fi, statErr := tmpFile.Stat()
			cerr := tmpFile.Close()
			if statErr != nil {
				return "", statErr
			}
			if cerr != nil {
				return "", cerr
			}
			return rootMetaVersion(fi), nil
		}
		if cerr := tmpFile.Close(); cerr != nil {
			return "", cerr
		}
		return rootVersionOf(data), nil
	}
	if isLarge {
		return prePublishVer, nil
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

	_, requireVersion := g.Version()
	return CommitAround(ctx, func() error {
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
		if err := walkRootParents(root, rel, false); err != nil {
			if requireVersion && errors.Is(err, fs.ErrNotExist) {
				return ErrVersionConflict
			}
			return err
		}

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
			var cur Version
			if info.Size() > contentHashMax {
				cur = rootMetaVersion(info)
			} else {
				cur, err = rootFileVersion(ctx, root, rel)
				if err != nil {
					return err
				}
			}
			if err := g.Check(true, cur); err != nil {
				return err
			}
		}
		return mapRootErr(root.Remove(rel))
	})
}

func (f *RootFS) Rename(ctx context.Context, src, dst Target, srcGuard, dstGuard Guard) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	srcRel, err := f.relOf(src)
	if err != nil {
		return err
	}
	dstRel, err := f.relOf(dst)
	if err != nil {
		return err
	}
	if srcRel == "." || dstRel == "." {
		return fmt.Errorf("%w: cannot rename root directory", ErrOutsideRoot)
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	_, srcRequireVer := srcGuard.Version()
	root, err := f.openRoot(false)
	if err != nil {
		if srcRequireVer && errors.Is(err, fs.ErrNotExist) {
			return ErrVersionConflict
		}
		return err
	}
	defer root.Close()
	if err := walkRootParents(root, srcRel, false); err != nil {
		if srcRequireVer && errors.Is(err, fs.ErrNotExist) {
			return ErrVersionConflict
		}
		return err
	}

	srcInfo, err := root.Lstat(srcRel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && srcRequireVer {
			return ErrVersionConflict
		}
		return mapRootErr(err)
	}
	if srcInfo.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("%w: refusing rename of symlink %s", ErrOutsideRoot, srcRel)
	}
	var srcVer Version
	if srcInfo.IsDir() {
		if srcGuard != Any() {
			return ErrVersionConflict
		}
	} else {
		if !srcInfo.Mode().IsRegular() {
			return fmt.Errorf("%s: not a regular file", srcRel)
		}
		if srcInfo.Size() > contentHashMax {
			srcVer = rootMetaVersion(srcInfo)
		} else {
			srcVer, err = rootFileVersion(ctx, root, srcRel)
			if err != nil {
				return err
			}
		}
		if err := srcGuard.Check(true, srcVer); err != nil {
			return err
		}
	}

	if srcRel == dstRel {
		if srcInfo.IsDir() {
			if dstGuard != Any() {
				return ErrVersionConflict
			}
			return nil
		}
		return dstGuard.Check(true, srcVer)
	}
	if srcInfo.IsDir() && strings.HasPrefix(dstRel, srcRel+"/") {
		return fmt.Errorf("execenv: cannot rename directory %s into its own subtree %s", srcRel, dstRel)
	}

	if err := checkRootRenameDst(ctx, root, dstRel, srcInfo.IsDir(), dstGuard); err != nil {
		return err
	}
	if err := walkRootParents(root, dstRel, true); err != nil {
		return err
	}
	return CommitAround(ctx, func() error {
		if dstGuard == CreateIfAbsent() && !srcInfo.IsDir() {
			linkErr := root.Link(srcRel, dstRel)
			switch {
			case linkErr == nil:
				return mapRootErr(root.Remove(srcRel))
			case errors.Is(linkErr, fs.ErrExist):
				return ErrVersionConflict
			}
		}
		if dstGuard == CreateIfAbsent() {
			if _, serr := root.Lstat(dstRel); serr == nil {
				return ErrVersionConflict
			} else if !errors.Is(serr, fs.ErrNotExist) {
				return mapRootErr(serr)
			}
		}
		return mapRootErr(root.Rename(srcRel, dstRel))
	})
}

func checkRootRenameDst(ctx context.Context, root *os.Root, dstRel string, srcIsDir bool, dstGuard Guard) error {
	parentErr := walkRootParents(root, dstRel, false)
	if errors.Is(parentErr, fs.ErrNotExist) {
		return dstGuard.Check(false, "")
	}
	if parentErr != nil {
		return parentErr
	}
	dstInfo, err := root.Lstat(dstRel)
	if errors.Is(err, fs.ErrNotExist) {
		return dstGuard.Check(false, "")
	}
	if err != nil {
		return mapRootErr(err)
	}
	if dstInfo.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("%w: refusing rename over symlink %s", ErrOutsideRoot, dstRel)
	}
	if dstInfo.IsDir() {
		if dstGuard != Any() {
			return ErrVersionConflict
		}
		if !srcIsDir {
			return fmt.Errorf("%s: is a directory", dstRel)
		}
		return nil
	}
	if srcIsDir {
		if dstGuard != Any() {
			return ErrVersionConflict
		}
		return fmt.Errorf("%s: not a directory", dstRel)
	}
	if !dstInfo.Mode().IsRegular() {
		return fmt.Errorf("%s: not a regular file", dstRel)
	}
	var dstVer Version
	if dstInfo.Size() > contentHashMax {
		dstVer = rootMetaVersion(dstInfo)
	} else {
		dstVer, err = rootFileVersion(ctx, root, dstRel)
		if err != nil {
			return err
		}
	}
	return dstGuard.Check(true, dstVer)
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
