//go:build darwin || linux

package fake

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/mochyai/mochy/internal/execenv"
)

// view is an opened world; it holds only the Ref, so it works after the
// instance that opened it is gone.
type view struct {
	p   *Provisioner
	ref execenv.Ref
}

func (v *view) Capabilities() execenv.Capabilities {
	return execenv.Capabilities{FS: true, Process: true}
}
func (v *view) FS() execenv.FS           { return fsys{v} }
func (v *view) Process() execenv.Process { return process{v} }
func (v *view) Ref() execenv.Ref         { return v.ref }

type fsys struct{ v *view }

// root returns the world's root if the world is reachable.
func (f fsys) root() (string, error) {
	f.v.p.b.mu.Lock()
	defer f.v.p.b.mu.Unlock()
	w, err := f.v.p.b.lookup(f.v.ref)
	if err != nil {
		return "", err
	}
	return w.root, nil
}

func (f fsys) Resolve(ctx context.Context, path string) (execenv.Target, error) {
	root, err := f.root()
	if err != nil {
		return execenv.Target{}, err
	}
	return resolve(root, path)
}

// resolve joins a relative p to root and takes an absolute p as given, as
// the machine provider does; the OS follows symlinks. DisplayPath is
// relative inside the root and absolute outside it.
func resolve(root, p string) (execenv.Target, error) {
	full := filepath.Join(root, p)
	if filepath.IsAbs(p) {
		full = filepath.Clean(p)
	}
	if rel, err := filepath.Rel(root, full); err == nil && filepath.IsLocal(rel) {
		return execenv.Target{Path: full, DisplayPath: filepath.ToSlash(rel)}, nil
	}
	return execenv.Target{Path: full, DisplayPath: filepath.ToSlash(full)}, nil
}

func versionOf(b []byte) execenv.Version {
	sum := sha256.Sum256(b)
	return execenv.Version(hex.EncodeToString(sum[:16]))
}

// current returns the version of the file at path, or exists=false.
func current(path string) (execenv.Version, bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return versionOf(b), true, nil
}

func infoOf(fi fs.FileInfo) execenv.Info {
	return execenv.Info{Name: fi.Name(), Size: fi.Size(), Mode: fi.Mode(), ModTime: fi.ModTime(), IsDir: fi.IsDir()}
}

func (f fsys) Stat(ctx context.Context, t execenv.Target) (execenv.Info, error) {
	if _, err := f.root(); err != nil {
		return execenv.Info{}, err
	}
	fi, err := os.Stat(t.Path)
	if err != nil {
		return execenv.Info{}, err
	}
	info := infoOf(fi)
	if fi.Mode().IsRegular() {
		v, _, err := current(t.Path)
		if err != nil {
			return execenv.Info{}, err
		}
		info.Version = v
	}
	return info, nil
}

func (f fsys) Read(ctx context.Context, t execenv.Target, off, max int64) ([]byte, execenv.Version, error) {
	if off < 0 || max <= 0 {
		return nil, "", fmt.Errorf("fake: read off %d max %d", off, max)
	}
	if _, err := f.root(); err != nil {
		return nil, "", err
	}
	b, err := os.ReadFile(t.Path)
	if err != nil {
		return nil, "", err
	}
	v := versionOf(b)
	off = min(off, int64(len(b)))
	return b[off : off+min(max, readChunk, int64(len(b))-off)], v, nil
}

// readChunk is the most one Read returns, as the machine provider's
// transfer chunk (machine/hostexec maxRead), so callers that read once
// instead of looping fail here too.
const readChunk = 128 << 10

// Write checks g and writes the file in place, as the machine provider
// does: through symlinks and hard links, keeping an existing file's mode.
func (f fsys) Write(ctx context.Context, t execenv.Target, data []byte, g execenv.Guard) (execenv.Version, error) {
	if _, err := f.root(); err != nil {
		return "", err
	}
	if err := checkGuard(t.Path, g); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(t.Path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(t.Path, data, 0o644); err != nil {
		return "", err
	}
	return versionOf(data), nil
}

func checkGuard(path string, g execenv.Guard) error {
	cur, exists, err := current(path)
	if err != nil {
		return err
	}
	return g.Check(exists, cur)
}

// Remove deletes a file under g, or an empty directory under Any. A missing
// target under Any is an fs.ErrNotExist error.
func (f fsys) Remove(ctx context.Context, t execenv.Target, g execenv.Guard) error {
	if _, err := f.root(); err != nil {
		return err
	}
	fi, err := os.Lstat(t.Path)
	if err == nil && fi.IsDir() {
		if g != execenv.Any() {
			return execenv.ErrVersionConflict
		}
	} else if err := checkGuard(t.Path, g); err != nil {
		return err
	}
	return os.Remove(t.Path)
}

func (f fsys) ReadDir(ctx context.Context, t execenv.Target) ([]execenv.Info, error) {
	if _, err := f.root(); err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(t.Path)
	if err != nil {
		return nil, err
	}
	out := make([]execenv.Info, 0, len(ents))
	for _, e := range ents {
		fi, err := e.Info()
		if err != nil {
			return nil, err
		}
		out = append(out, infoOf(fi))
	}
	return out, nil
}
