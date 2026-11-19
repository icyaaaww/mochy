//go:build darwin || linux || windows

package hostexec

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// resolveIn joins a relative p to root. An absolute p is used as given and
// the OS follows symlinks: the root is only a default, not a boundary
// (910e189 cmd/mochy/ops.go:454-465 abs()). On Windows a path rooted
// without a drive (/tmp/x) is on the root's drive, and a bare drive (D:)
// is that drive's root; elsewhere a path has no volume.
func resolveIn(root, p string) string {
	vol := filepath.VolumeName(p)
	switch {
	case filepath.IsAbs(p):
		return filepath.Clean(p)
	case vol != "" && vol == p:
		return p + string(filepath.Separator)
	case vol == "" && strings.HasPrefix(filepath.ToSlash(p), "/"):
		return filepath.Clean(filepath.VolumeName(root) + p)
	}
	return filepath.Join(root, p)
}

// target resolves a request path in its world on every op.
func (e *Executor) target(ref World, p string) (root, full string, err error) {
	w, err := e.lookup(ref)
	if err != nil {
		return "", "", err
	}
	return w.Root, resolveIn(w.Root, p), nil
}

// resolve answers a relative path as the root-relative slash path it names,
// and a path that carries its own location (absolute, a bare drive, or
// rooted without a drive) as the absolute slash path it resolves to, as the
// old client's abs did (910e189 cmd/mochy/ops.go:454-465). The root is the
// default for a relative path only.
func (e *Executor) resolve(r PathReq) (ResolveRes, error) {
	root, full, err := e.target(r.World, r.Path)
	if err != nil {
		return ResolveRes{}, err
	}
	if !independent(r.Path) {
		if rel, err := filepath.Rel(root, full); err == nil && filepath.IsLocal(rel) {
			return ResolveRes{Path: filepath.ToSlash(rel)}, nil
		}
	}
	return ResolveRes{Path: filepath.ToSlash(full)}, nil
}

// independent reports whether p names its own location rather than one
// relative to the root, so resolveIn uses it as given.
func independent(p string) bool {
	vol := filepath.VolumeName(p)
	return filepath.IsAbs(p) || vol != "" && vol == p || vol == "" && strings.HasPrefix(filepath.ToSlash(p), "/")
}

// fsErr maps a missing file to CodeNotExist; other errors fail the call.
func fsErr(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return refuse(CodeNotExist, "%v", err)
	}
	return err
}

func versionOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

// hashRead streams f once: it returns the version of the whole file and the
// at most n bytes from off, so a chunked read never holds the whole file.
func hashRead(f io.Reader, off, n int64) (string, []byte, error) {
	h := sha256.New()
	var part bytes.Buffer
	pos := int64(0)
	buf := make([]byte, 64<<10)
	for {
		k, err := f.Read(buf)
		b := buf[:k]
		h.Write(b)
		if lo, hi := max(off-pos, 0), min(off+n-pos, int64(k)); lo < hi {
			part.Write(b[lo:hi])
		}
		pos += int64(k)
		if errors.Is(err, io.EOF) {
			sum := h.Sum(nil)
			return hex.EncodeToString(sum[:16]), part.Bytes(), nil
		}
		if err != nil {
			return "", nil, err
		}
	}
}

// current returns the version of the file at path, or exists=false.
func current(path string) (string, bool, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	v, _, err := hashRead(f, 0, 0)
	return v, err == nil, err
}

func infoOf(fi fs.FileInfo) Info {
	return Info{Name: fi.Name(), Size: fi.Size(), Mode: uint32(fi.Mode()), ModUnix: fi.ModTime().UnixNano(), IsDir: fi.IsDir()}
}

func (e *Executor) stat(r PathReq) (Info, error) {
	_, full, err := e.target(r.World, r.Path)
	if err != nil {
		return Info{}, err
	}
	fi, err := os.Stat(full)
	if err != nil {
		return Info{}, fsErr(err)
	}
	info := infoOf(fi)
	if fi.Mode().IsRegular() {
		v, _, err := current(full)
		if err != nil {
			return Info{}, fsErr(err)
		}
		info.Version = v
	}
	return info, nil
}

// openRegular opens a regular file for reading, checking the opened file
// so a path swapped after a stat cannot slip past, without blocking on a
// FIFO (910e189 cmd/mochy/ops.go:308-326).
func openRegular(path, name string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fsErr(err)
	}
	fi, err := f.Stat()
	switch {
	case err != nil:
	case fi.IsDir():
		err = refuse(CodeInvalid, "%s is a directory", name)
	case !fi.Mode().IsRegular():
		err = refuse(CodeInvalid, "%s is not a regular file", name)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// readFile returns at most maxRead bytes from r.Off; callers read on from
// the next offset until a read returns nothing.
func (e *Executor) readFile(r FSReadReq) (FSReadRes, error) {
	if r.Off < 0 || r.Max <= 0 {
		return FSReadRes{}, refuse(CodeInvalid, "read off %d max %d", r.Off, r.Max)
	}
	_, full, err := e.target(r.World, r.Path)
	if err != nil {
		return FSReadRes{}, err
	}
	f, err := openRegular(full, r.Path)
	if err != nil {
		return FSReadRes{}, err
	}
	defer f.Close()
	v, b, err := hashRead(f, r.Off, min(r.Max, maxRead))
	if err != nil {
		return FSReadRes{}, err
	}
	return FSReadRes{Data: b, Version: v}, nil
}

func checkGuard(path string, g Guard) error {
	if g.Kind == GuardAny {
		return nil
	}
	cur, exists, err := current(path)
	if err != nil {
		return err
	}
	switch g.Kind {
	case GuardAbsent:
		if exists {
			return refuse(CodeConflict, "file exists")
		}
	case GuardVersion:
		if !exists || cur != g.Version {
			return refuse(CodeConflict, "version changed")
		}
	default:
		return refuse(CodeInvalid, "guard %q", g.Kind)
	}
	return nil
}

// writeFile checks the guard and writes the file in place under the write
// lock, as 910e189 writePart (cmd/mochy/ops.go:418-436): the OS follows a
// symlink, a hard link keeps sharing the inode, and an existing file keeps
// its mode and owner. A new file is created 0644 with its parents.
func (e *Executor) writeFile(r FSWriteReq) (FSWriteRes, error) {
	_, full, err := e.target(r.World, r.Path)
	if err != nil {
		return FSWriteRes{}, err
	}
	e.fmu.Lock()
	defer e.fmu.Unlock()
	if err := checkGuard(full, r.Guard); err != nil {
		return FSWriteRes{}, err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return FSWriteRes{}, err
	}
	if err := os.WriteFile(full, r.Data, 0o644); err != nil {
		return FSWriteRes{}, err
	}
	return FSWriteRes{Version: versionOf(r.Data)}, nil
}

// removeFile deletes a file under its guard, or an empty directory under
// GuardAny.
func (e *Executor) removeFile(r FSRemoveReq) error {
	_, full, err := e.target(r.World, r.Path)
	if err != nil {
		return err
	}
	e.fmu.Lock()
	defer e.fmu.Unlock()
	fi, err := os.Lstat(full)
	if err == nil && fi.IsDir() {
		if r.Guard.Kind != GuardAny {
			return refuse(CodeConflict, "a directory has no version")
		}
	} else if err := checkGuard(full, r.Guard); err != nil {
		return err
	}
	return fsErr(os.Remove(full))
}

func (e *Executor) readDir(r PathReq) (ReadDirRes, error) {
	_, full, err := e.target(r.World, r.Path)
	if err != nil {
		return ReadDirRes{}, err
	}
	ents, err := os.ReadDir(full)
	if err != nil {
		return ReadDirRes{}, fsErr(err)
	}
	out := ReadDirRes{Entries: make([]Info, 0, len(ents))}
	for _, d := range ents {
		fi, err := d.Info()
		if err != nil {
			return ReadDirRes{}, fsErr(err)
		}
		out.Entries = append(out.Entries, infoOf(fi))
	}
	return out, nil
}
