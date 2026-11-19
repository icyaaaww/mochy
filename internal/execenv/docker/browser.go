package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/docker/api/types/container"

	"github.com/mochyai/mochy/internal/execenv"
)

// maxSymlinkHops bounds the links one browser path resolves through.
const maxSymlinkHops = 8

var _ execenv.Browser = (*world)(nil)

// ListFiles lists path's direct children, directories and regular files
// only, links resolved; at most scanLimit are read.
func (w *world) ListFiles(ctx context.Context, requested string, scanLimit int) ([]execenv.BrowseEntry, bool, error) {
	clean, err := normalizeBrowserPath(requested)
	if err != nil {
		return nil, false, err
	}
	resolved, st, err := w.resolveBrowserPath(ctx, clean)
	if err != nil {
		return nil, false, err
	}
	if !st.Mode.IsDir() {
		return nil, false, fmt.Errorf("%w: %s is not a directory", execenv.ErrNotRegular, clean)
	}
	if scanLimit <= 0 {
		scanLimit = 10000
	}
	r, err := w.p.helper(ctx, w.id, directoryListCommand(resolved, scanLimit+1), nil)
	if err != nil {
		return nil, false, fmt.Errorf("docker: list directory %s: %w", clean, err)
	}
	if r.code != 0 {
		return nil, false, fmt.Errorf("docker: list directory %s: exit %d: %s", clean, r.code, bytes.TrimSpace(r.stderr))
	}
	raw := bytes.Split(r.stdout, []byte{0})
	if len(raw) > 0 && len(raw[len(raw)-1]) == 0 {
		raw = raw[:len(raw)-1]
	} else if r.truncated && len(raw) > 0 {
		raw = raw[:len(raw)-1]
	}
	truncated := r.truncated || len(raw) > scanLimit
	if len(raw) > scanLimit {
		raw = raw[:scanLimit]
	}
	return collectBrowserEntries(raw, clean, func(listed string) (container.PathStat, error) {
		_, st, err := w.resolveBrowserPath(ctx, listed)
		return st, err
	}), truncated, nil
}

const directoryListScript = `fifo="/tmp/devops-file-preview-list-$$"
cleanup() { rm -f "$fifo"; }
trap cleanup EXIT INT TERM
mkfifo "$fifo" || exit 1
find "$1" -mindepth 1 -maxdepth 1 -print0 >"$fifo" &
finder=$!
count=0
limited=0
while IFS= read -r -d "" item; do
  printf '%s\0' "$item"
  count=$((count + 1))
  if [ "$count" -ge "$2" ]; then
    limited=1
    break
  fi
done <"$fifo"
if [ "$limited" -eq 1 ]; then
  kill "$finder" 2>/dev/null || true
  wait "$finder" 2>/dev/null || true
  exit 0
fi
wait "$finder"`

// directoryListCommand passes the path as an argument, never in the
// script.
func directoryListCommand(resolved string, limit int) []string {
	return []string{"sh", "-c", directoryListScript, "file-preview-list", resolved, strconv.Itoa(limit)}
}

func collectBrowserEntries(raw [][]byte, clean string, resolve func(string) (container.PathStat, error)) []execenv.BrowseEntry {
	entries := make([]execenv.BrowseEntry, 0, len(raw))
	for _, item := range raw {
		listed := string(item)
		entryPath := path.Join(clean, path.Base(listed))
		st, err := resolve(listed)
		if err != nil || !st.Mode.IsDir() && !st.Mode.IsRegular() {
			continue
		}
		entries = append(entries, execenv.BrowseEntry{
			Name: path.Base(entryPath), Path: entryPath, IsDir: st.Mode.IsDir(), IsRegular: st.Mode.IsRegular(),
			Size: st.Size, ModTime: st.Mtime,
		})
	}
	return entries
}

// OpenFile streams a regular file out of the container.
func (w *world) OpenFile(ctx context.Context, requested string) (execenv.BrowseFile, error) {
	clean, err := normalizeBrowserPath(requested)
	if err != nil {
		return execenv.BrowseFile{}, err
	}
	resolved, st, err := w.resolveBrowserPath(ctx, clean)
	if err != nil {
		return execenv.BrowseFile{}, err
	}
	if !st.Mode.IsRegular() {
		return execenv.BrowseFile{}, fmt.Errorf("%w: %s is not a regular file", execenv.ErrNotRegular, clean)
	}
	rc, _, err := w.p.cli.CopyFromContainer(ctx, w.id, resolved)
	if err != nil {
		if cerrdefs.IsNotFound(err) {
			return execenv.BrowseFile{}, fmt.Errorf("docker: open %s: %w", clean, fs.ErrNotExist)
		}
		return execenv.BrowseFile{}, fmt.Errorf("docker: open file %s: %w", clean, classify(err))
	}
	tr := tar.NewReader(rc)
	hdr, err := tr.Next()
	if err != nil {
		rc.Close()
		if errors.Is(err, io.EOF) {
			return execenv.BrowseFile{}, fmt.Errorf("docker: empty archive for %s: %w", clean, fs.ErrNotExist)
		}
		return execenv.BrowseFile{}, fmt.Errorf("docker: read archive header for %s: %w", clean, err)
	}
	if !hdr.FileInfo().Mode().IsRegular() {
		rc.Close()
		return execenv.BrowseFile{}, fmt.Errorf("%w: %s is not a regular file", execenv.ErrNotRegular, clean)
	}
	if hdr.Size != st.Size {
		rc.Close()
		return execenv.BrowseFile{}, fmt.Errorf("docker: file changed while opening %s", clean)
	}
	return execenv.BrowseFile{
		ReadCloser: tarEntry{Reader: io.LimitReader(tr, hdr.Size), Closer: rc},
		Entry:      execenv.BrowseEntry{Name: path.Base(clean), Path: clean, IsRegular: true, Size: hdr.Size, ModTime: st.Mtime},
	}, nil
}

type tarEntry struct {
	io.Reader
	io.Closer
}

// normalizeBrowserPath refuses a path that is not absolute or that lies
// under /proc, /sys or /dev, judged by whole path segments.
func normalizeBrowserPath(value string) (string, error) {
	if value == "" || strings.ContainsRune(value, 0) || !strings.HasPrefix(value, "/") {
		return "", fmt.Errorf("%w: path must be absolute", execenv.ErrPathRefused)
	}
	clean := path.Clean(value)
	for _, root := range []string{"/proc", "/sys", "/dev"} {
		if clean == root || strings.HasPrefix(clean, root+"/") {
			return "", fmt.Errorf("%w: path %s is not browsable", execenv.ErrPathRefused, clean)
		}
	}
	return clean, nil
}

func (w *world) resolveBrowserPath(ctx context.Context, requested string) (string, container.PathStat, error) {
	return resolveBrowserPathWithStat(requested, func(value string) (container.PathStat, error) {
		return w.p.cli.ContainerStatPath(ctx, w.id, value)
	})
}

// resolveBrowserPathWithStat resolves symbolic links one segment at a
// time, at most maxSymlinkHops of them, and checks every rewritten path
// again, so a link cannot lead into a refused file system.
func resolveBrowserPathWithStat(requested string, statPath func(string) (container.PathStat, error)) (string, container.PathStat, error) {
	current, err := normalizeBrowserPath(requested)
	if err != nil {
		return "", container.PathStat{}, err
	}
	hops := 0
	for {
		if current == "/" {
			st, err := statBrowserPath(statPath, current)
			return current, st, err
		}
		parts := strings.Split(strings.TrimPrefix(current, "/"), "/")
		resolved := "/"
		var final container.PathStat
		rewritten := false
		for i, part := range parts {
			candidate := path.Join(resolved, part)
			st, err := statBrowserPath(statPath, candidate)
			if err != nil {
				return "", container.PathStat{}, err
			}
			if st.LinkTarget == "" {
				resolved, final = candidate, st
				continue
			}
			hops++
			if hops > maxSymlinkHops {
				return "", container.PathStat{}, fmt.Errorf("%w: too many symbolic links", execenv.ErrPathRefused)
			}
			target := st.LinkTarget
			if !path.IsAbs(target) {
				target = path.Join(path.Dir(candidate), target)
			}
			if i+1 < len(parts) {
				target = path.Join(target, path.Join(parts[i+1:]...))
			}
			if current, err = normalizeBrowserPath(target); err != nil {
				return "", container.PathStat{}, err
			}
			rewritten = true
			break
		}
		if !rewritten {
			return resolved, final, nil
		}
	}
}

func statBrowserPath(statPath func(string) (container.PathStat, error), value string) (container.PathStat, error) {
	st, err := statPath(value)
	if err == nil {
		return st, nil
	}
	if cerrdefs.IsNotFound(err) {
		return container.PathStat{}, fmt.Errorf("docker: %s: %w", value, fs.ErrNotExist)
	}
	return container.PathStat{}, fmt.Errorf("docker: stat %s: %w", value, classify(err))
}
