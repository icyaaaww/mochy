package e2b

import (
	"context"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/execenv/sandboxhelper"
)

const maxSymlinkHops = 8

var _ execenv.Browser = (*world)(nil)

// ListFiles lists direct children of requested (directories and regular files,
// links resolved) while unconditionally refusing /proc, /sys, and /dev.
func (w *world) ListFiles(ctx context.Context, requested string, scanLimit int) ([]execenv.BrowseEntry, bool, error) {
	clean, err := sandboxhelper.NormalizeBrowserPath(requested)
	if err != nil {
		return nil, false, err
	}
	conn, err := w.p.connFor(ctx, w.id)
	if err != nil {
		return nil, false, err
	}
	resolved, st, err := w.resolveBrowserPath(ctx, conn, clean)
	if err != nil {
		return nil, false, err
	}
	if !st.fileMode().IsDir() {
		return nil, false, fmt.Errorf("%w: %s is not a directory", execenv.ErrNotRegular, clean)
	}
	if scanLimit <= 0 {
		scanLimit = 10000
	}
	if lsEntries, truncated, usedHelper, err := w.listHelperEntries(ctx, conn, resolved, scanLimit); err != nil {
		return nil, false, fmt.Errorf("e2b: list directory %s: %w", clean, err)
	} else if usedHelper {
		entries := make([]execenv.BrowseEntry, 0, len(lsEntries))
		for _, e := range lsEntries {
			if e.Name == "" || e.Name == "." || e.Name == ".." {
				continue
			}
			entryPath := sandboxhelper.JoinChild(clean, e.Name)
			listed := sandboxhelper.JoinChild(resolved, e.Name)
			if _, err := sandboxhelper.NormalizeBrowserPath(entryPath); err != nil {
				continue
			}
			if _, err := sandboxhelper.NormalizeBrowserPath(listed); err != nil {
				continue
			}
			if e.IsSymlink {
				_, childStat, err := w.resolveBrowserPath(ctx, conn, listed)
				if err != nil {
					continue
				}
				mode := childStat.fileMode()
				if !mode.IsDir() && !mode.IsRegular() {
					continue
				}
				entries = append(entries, execenv.BrowseEntry{
					Name:      e.Name,
					Path:      entryPath,
					IsDir:     mode.IsDir(),
					IsRegular: mode.IsRegular(),
					Size:      int64(childStat.Size),
					ModTime:   childStat.modTime(),
				})
				continue
			}
			if !e.IsDir && !e.IsRegular {
				continue
			}
			var modTime time.Time
			if e.ModUnix > 0 {
				modTime = time.Unix(e.ModUnix, 0).UTC()
			}
			entries = append(entries, execenv.BrowseEntry{
				Name:      e.Name,
				Path:      entryPath,
				IsDir:     e.IsDir,
				IsRegular: e.IsRegular,
				Size:      e.Size,
				ModTime:   modTime,
			})
		}
		return entries, truncated, nil
	}
	names, truncated, err := w.listEnvdChildNames(ctx, conn, resolved, scanLimit)
	if err != nil {
		return nil, false, fmt.Errorf("e2b: list directory %s: %w", clean, err)
	}
	entries := make([]execenv.BrowseEntry, 0, len(names))
	for _, name := range names {
		if name == "" || name == "." || name == ".." {
			continue
		}
		entryPath := sandboxhelper.JoinChild(clean, name)
		listed := sandboxhelper.JoinChild(resolved, name)
		if _, err := sandboxhelper.NormalizeBrowserPath(entryPath); err != nil {
			continue
		}
		if _, err := sandboxhelper.NormalizeBrowserPath(listed); err != nil {
			continue
		}
		_, childStat, err := w.resolveBrowserPath(ctx, conn, listed)
		if err != nil {
			continue
		}
		mode := childStat.fileMode()
		if !mode.IsDir() && !mode.IsRegular() {
			continue
		}
		entries = append(entries, execenv.BrowseEntry{
			Name:      name,
			Path:      entryPath,
			IsDir:     mode.IsDir(),
			IsRegular: mode.IsRegular(),
			Size:      int64(childStat.Size),
			ModTime:   childStat.modTime(),
		})
	}
	return entries, truncated, nil
}

func (w *world) listHelperEntries(ctx context.Context, conn sandboxConn, resolved string, scanLimit int) ([]sandboxhelper.LSEntry, bool, bool, error) {
	hasHelper, err := w.p.ensureHelper(ctx, conn)
	if err != nil || !hasHelper {
		return nil, false, false, nil
	}
	r, err := w.p.execRun(ctx, conn, "", sandboxhelper.HelperBinPath, []string{"ls", resolved, strconv.Itoa(scanLimit)}, nil, w.p.cfg.MaxOutputBytes)
	if err != nil {
		return nil, false, false, err
	}
	if r.code != 0 {
		return nil, false, false, nil
	}
	entries, truncated, derr := sandboxhelper.DecodeLSEntries(r.stdout)
	if derr != nil {
		return nil, false, false, nil
	}
	return entries, truncated, true, nil
}

func (w *world) listEnvdChildNames(ctx context.Context, conn sandboxConn, resolved string, scanLimit int) ([]string, bool, error) {
	ents, err := w.p.envdListDir(ctx, conn, resolved, 1)
	if err != nil {
		return nil, false, err
	}
	truncated := len(ents) > scanLimit
	if truncated {
		ents = ents[:scanLimit]
	}
	names := make([]string, 0, len(ents))
	for _, e := range ents {
		if e.Name != "" {
			names = append(names, e.Name)
		}
	}
	return names, truncated, nil
}

// OpenFile streams a regular file out of the sandbox via envd GET /files.
func (w *world) OpenFile(ctx context.Context, requested string) (execenv.BrowseFile, error) {
	clean, err := sandboxhelper.NormalizeBrowserPath(requested)
	if err != nil {
		return execenv.BrowseFile{}, err
	}
	conn, err := w.p.connFor(ctx, w.id)
	if err != nil {
		return execenv.BrowseFile{}, err
	}
	resolved, st, err := w.resolveBrowserPath(ctx, conn, clean)
	if err != nil {
		return execenv.BrowseFile{}, err
	}
	if !st.fileMode().IsRegular() {
		return execenv.BrowseFile{}, fmt.Errorf("%w: %s is not a regular file", execenv.ErrNotRegular, clean)
	}
	rc, err := w.p.envdReadFile(ctx, conn, resolved)
	if err != nil {
		return execenv.BrowseFile{}, err
	}
	return execenv.BrowseFile{
		ReadCloser: rc,
		Entry: execenv.BrowseEntry{
			Name:      path.Base(clean),
			Path:      clean,
			IsRegular: true,
			Size:      int64(st.Size),
			ModTime:   st.modTime(),
		},
	}, nil
}

func (w *world) resolveBrowserPath(ctx context.Context, conn sandboxConn, requested string) (string, envdEntryInfo, error) {
	current, err := sandboxhelper.NormalizeBrowserPath(requested)
	if err != nil {
		return "", envdEntryInfo{}, err
	}
	hops := 0
	for {
		if current == "/" {
			st, err := w.p.envdStat(ctx, conn, current)
			return current, st, err
		}
		parts := strings.Split(strings.TrimPrefix(current, "/"), "/")
		resolved := "/"
		var final envdEntryInfo
		rewritten := false
		for i, part := range parts {
			candidate := path.Join(resolved, part)
			st, err := w.p.envdStat(ctx, conn, candidate)
			if err != nil {
				return "", envdEntryInfo{}, err
			}
			if !st.IsSymlink && st.Type != "FILE_TYPE_SYMLINK" {
				resolved, final = candidate, st
				continue
			}
			hops++
			if hops > maxSymlinkHops {
				return "", envdEntryInfo{}, fmt.Errorf("%w: too many symbolic links", execenv.ErrPathRefused)
			}
			target := st.SymlinkTarget
			if !path.IsAbs(target) {
				target = path.Join(path.Dir(candidate), target)
			}
			if i+1 < len(parts) {
				target = path.Join(target, path.Join(parts[i+1:]...))
			}
			if current, err = sandboxhelper.NormalizeBrowserPath(target); err != nil {
				return "", envdEntryInfo{}, err
			}
			rewritten = true
			break
		}
		if !rewritten {
			return resolved, final, nil
		}
	}
}
