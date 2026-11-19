package docker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/docker/api/types/container"

	"github.com/mochyai/mochy/internal/execenv"
)

// fsys is a container's files, read through the daemon's archive API and
// written in place by a helper command. Paths are not confined: a relative
// path starts at the work dir, an absolute one is used as given.
type fsys struct{ w *world }

func (f fsys) Resolve(ctx context.Context, p string) (execenv.Target, error) {
	// The inspection makes an unreachable daemon or a removed container
	// fail here, as every other FS call would.
	if _, err := f.w.p.container(ctx, f.w.ref); err != nil {
		return execenv.Target{}, err
	}
	root, _, err := f.w.p.probe(ctx, f.w.id)
	if err != nil {
		return execenv.Target{}, err
	}
	full := path.Clean(p)
	if !path.IsAbs(p) {
		full = path.Join(root, p)
	}
	display := full
	if root == "/" {
		display = strings.TrimPrefix(full, "/")
	} else if rel, ok := strings.CutPrefix(full, root+"/"); ok {
		display = rel
	} else if full == root {
		display = "."
	}
	if display == "" {
		display = "."
	}
	return execenv.Target{Path: full, DisplayPath: display}, nil
}

// statPath stats p, links resolved: a missing file is fs.ErrNotExist, a
// missing container ErrNotFound.
func (f fsys) statPath(ctx context.Context, p string) (container.PathStat, string, error) {
	st, err := f.w.p.cli.ContainerStatPath(ctx, f.w.id, p)
	if err == nil && st.LinkTarget != "" {
		target := st.LinkTarget
		st, err = f.w.p.cli.ContainerStatPath(ctx, f.w.id, target)
		p = target
	}
	if err != nil {
		return st, "", f.notExist(ctx, p, err)
	}
	return st, p, nil
}

// notExist tells a missing file from a missing container: the daemon
// answers not found for both.
func (f fsys) notExist(ctx context.Context, p string, err error) error {
	if !cerrdefs.IsNotFound(err) {
		return classify(err)
	}
	if _, cerr := f.w.p.container(ctx, f.w.ref); cerr != nil {
		return cerr
	}
	return fmt.Errorf("docker: %s: %w", p, fs.ErrNotExist)
}

func versionOf(b []byte) execenv.Version {
	sum := sha256.Sum256(b)
	return execenv.Version(hex.EncodeToString(sum[:16]))
}

// content is the whole regular file at p and its version.
func (f fsys) content(ctx context.Context, p string) ([]byte, execenv.Version, error) {
	st, real, err := f.statPath(ctx, p)
	if err != nil {
		return nil, "", err
	}
	if st.Mode.IsDir() {
		return nil, "", fmt.Errorf("docker: %s is a directory", p)
	}
	rc, _, err := f.w.p.cli.CopyFromContainer(ctx, f.w.id, real)
	if err != nil {
		return nil, "", f.notExist(ctx, real, err)
	}
	defer rc.Close()
	files, err := unpackTar(rc, f.w.p.cfg.MemoryBytes)
	if err != nil {
		return nil, "", fmt.Errorf("docker: read %s: %w", p, err)
	}
	data, ok := files[path.Base(real)]
	if !ok {
		for _, d := range files {
			data, ok = d, true
			break
		}
	}
	if !ok {
		return nil, "", fmt.Errorf("docker: %s is not a regular file", p)
	}
	return data, versionOf(data), nil
}

func (f fsys) Stat(ctx context.Context, t execenv.Target) (execenv.Info, error) {
	st, _, err := f.statPath(ctx, t.Path)
	if err != nil {
		return execenv.Info{}, err
	}
	info := execenv.Info{Name: path.Base(t.Path), Size: st.Size, Mode: st.Mode, ModTime: st.Mtime, IsDir: st.Mode.IsDir()}
	if st.Mode.IsRegular() {
		_, v, err := f.content(ctx, t.Path)
		if err != nil {
			return execenv.Info{}, err
		}
		info.Version = v
	}
	return info, nil
}

// maxChunk bounds the bytes one Read returns.
const maxChunk = 4 << 20

func (f fsys) Read(ctx context.Context, t execenv.Target, off, max int64) ([]byte, execenv.Version, error) {
	if off < 0 || max <= 0 {
		return nil, "", fmt.Errorf("docker: read off %d max %d", off, max)
	}
	data, v, err := f.content(ctx, t.Path)
	if err != nil {
		return nil, "", err
	}
	if off >= int64(len(data)) {
		return nil, v, nil
	}
	end := min(int64(len(data)), off+min(max, maxChunk))
	return data[off:end], v, nil
}

// current is the version of the file at p, exists=false when there is none.
func (f fsys) current(ctx context.Context, p string) (execenv.Version, bool, error) {
	_, v, err := f.content(ctx, p)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	return v, err == nil, err
}

func (f fsys) check(ctx context.Context, p string, g execenv.Guard) error {
	if g == execenv.Any() {
		return nil
	}
	cur, exists, err := f.current(ctx, p)
	if err != nil {
		return err
	}
	return g.Check(exists, cur)
}

func (f fsys) Write(ctx context.Context, t execenv.Target, data []byte, g execenv.Guard) (execenv.Version, error) {
	if err := f.check(ctx, t.Path, g); err != nil {
		return "", err
	}
	if data == nil {
		data = []byte{}
	}
	r, err := f.w.p.sh(ctx, f.w.id, writeScript, data, t.Path)
	if err != nil {
		return "", err
	}
	if r.code != 0 {
		return "", fmt.Errorf("docker: write %s: %s", t.DisplayPath, bytes.TrimSpace(r.stderr))
	}
	return versionOf(data), nil
}

func (f fsys) Remove(ctx context.Context, t execenv.Target, g execenv.Guard) error {
	if g != execenv.Any() {
		if st, _, err := f.statPath(ctx, t.Path); err == nil && st.Mode.IsDir() {
			return fmt.Errorf("%w: a directory has no version", execenv.ErrVersionConflict)
		}
	}
	if err := f.check(ctx, t.Path, g); err != nil {
		return err
	}
	r, err := f.w.p.sh(ctx, f.w.id, removeScript, nil, t.Path)
	if err != nil {
		return err
	}
	switch r.code {
	case 0:
		return nil
	case 3:
		return fmt.Errorf("docker: %s: %w", t.DisplayPath, fs.ErrNotExist)
	}
	return fmt.Errorf("docker: remove %s: %s", t.DisplayPath, bytes.TrimSpace(r.stderr))
}

func (f fsys) ReadDir(ctx context.Context, t execenv.Target) ([]execenv.Info, error) {
	r, err := f.w.p.sh(ctx, f.w.id, readDirScript, nil, t.Path)
	if err != nil {
		return nil, err
	}
	switch r.code {
	case 0:
	case 3:
		return nil, fmt.Errorf("docker: %s: %w", t.DisplayPath, fs.ErrNotExist)
	case 4:
		return nil, fmt.Errorf("docker: %s is not a directory", t.DisplayPath)
	default:
		return nil, fmt.Errorf("docker: list %s: %s", t.DisplayPath, bytes.TrimSpace(r.stderr))
	}
	if r.truncated {
		return nil, fmt.Errorf("docker: list %s: listing over %d bytes", t.DisplayPath, f.w.p.cfg.MaxOutputBytes)
	}
	var out []execenv.Info
	for rec := range bytes.SplitSeq(r.stdout, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		info, err := parseDirEntry(string(rec))
		if err != nil {
			return nil, fmt.Errorf("docker: list %s: %w", t.DisplayPath, err)
		}
		out = append(out, info)
	}
	slices.SortFunc(out, func(a, b execenv.Info) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// parseDirEntry reads "MODE SIZE MTIME NAME", MODE the raw hex st_mode.
func parseDirEntry(s string) (execenv.Info, error) {
	f := strings.SplitN(s, " ", 4)
	if len(f) != 4 {
		return execenv.Info{}, fmt.Errorf("entry %q", s)
	}
	raw, err1 := strconv.ParseUint(f[0], 16, 32)
	size, err2 := strconv.ParseInt(f[1], 10, 64)
	mtime, err3 := strconv.ParseInt(f[2], 10, 64)
	if err := errors.Join(err1, err2, err3); err != nil {
		return execenv.Info{}, fmt.Errorf("entry %q: %w", s, err)
	}
	mode := unixMode(uint32(raw))
	return execenv.Info{Name: f[3], Size: size, Mode: mode, ModTime: time.Unix(mtime, 0), IsDir: mode.IsDir()}, nil
}

// unixMode is a Linux st_mode as an fs.FileMode.
func unixMode(m uint32) fs.FileMode {
	mode := fs.FileMode(m & 0o777)
	switch m & 0o170000 {
	case 0o040000:
		mode |= fs.ModeDir
	case 0o120000:
		mode |= fs.ModeSymlink
	case 0o010000:
		mode |= fs.ModeNamedPipe
	case 0o140000:
		mode |= fs.ModeSocket
	case 0o020000:
		mode |= fs.ModeDevice | fs.ModeCharDevice
	case 0o060000:
		mode |= fs.ModeDevice
	}
	if m&0o4000 != 0 {
		mode |= fs.ModeSetuid
	}
	if m&0o2000 != 0 {
		mode |= fs.ModeSetgid
	}
	if m&0o1000 != 0 {
		mode |= fs.ModeSticky
	}
	return mode
}
