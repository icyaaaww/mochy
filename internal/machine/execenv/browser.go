package execenv

import (
	"context"
	"io"
	"path"
	"strings"

	"github.com/mochyai/mochy/internal/execenv"
)

// The browser uses slash paths on every client. A Windows drive is shown
// as /C:/... in the navigation hierarchy, but sent to the device as C:/....
func (w *world) browserTarget(ctx context.Context, name string) (execenv.Target, error) {
	if !path.IsAbs(name) || strings.ContainsRune(name, 0) {
		return execenv.Target{}, execenv.ErrPathRefused
	}
	name = path.Clean(name)
	top, _, _ := strings.Cut(strings.TrimPrefix(name, "/"), "/")
	switch top {
	case "proc", "sys", "dev":
		return execenv.Target{}, execenv.ErrPathRefused
	}
	if w.windows && len(top) == 2 && top[1] == ':' {
		name = strings.TrimPrefix(name, "/")
		if name == top {
			name += "/"
		}
	}
	return w.FS().Resolve(ctx, name)
}

func browserEntry(p string, i execenv.Info) execenv.BrowseEntry {
	return execenv.BrowseEntry{Name: path.Base(p), Path: p, IsDir: i.IsDir, IsRegular: i.Mode.IsRegular(), Size: i.Size, ModTime: i.ModTime}
}

func (w *world) ListFiles(ctx context.Context, name string, limit int) ([]execenv.BrowseEntry, bool, error) {
	target, err := w.browserTarget(ctx, name)
	if err != nil {
		return nil, false, err
	}
	entries, err := w.FS().ReadDir(ctx, target)
	if err != nil {
		return nil, false, err
	}
	truncated := len(entries) > limit
	if truncated {
		entries = entries[:limit]
	}
	out := make([]execenv.BrowseEntry, 0, len(entries))
	for _, i := range entries {
		if !i.IsDir && !i.Mode.IsRegular() {
			continue
		}
		out = append(out, browserEntry(path.Join(name, i.Name), i))
	}
	return out, truncated, nil
}

func (w *world) OpenFile(ctx context.Context, name string) (execenv.BrowseFile, error) {
	t, err := w.browserTarget(ctx, name)
	if err != nil {
		return execenv.BrowseFile{}, err
	}
	f := w.FS()
	i, err := f.Stat(ctx, t)
	if err != nil {
		return execenv.BrowseFile{}, err
	}
	if !i.Mode.IsRegular() {
		return execenv.BrowseFile{}, execenv.ErrNotRegular
	}
	reader, version, err := execenv.NewReader(ctx, f, t)
	if err != nil {
		return execenv.BrowseFile{}, err
	}
	if version != i.Version {
		return execenv.BrowseFile{}, execenv.ErrVersionConflict
	}
	return execenv.BrowseFile{ReadCloser: io.NopCloser(reader), Entry: browserEntry(name, i)}, nil
}
