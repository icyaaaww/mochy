package execenv

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
)

func (f *RootFS) Walk(ctx context.Context, t Target, spec WalkSpec) (WalkResult, error) {
	if err := ctx.Err(); err != nil {
		return WalkResult{}, err
	}
	matchers, err := CompileWalkRegex(spec.MatchRegex)
	if err != nil {
		return WalkResult{}, err
	}
	rel, err := f.relOf(t)
	if err != nil {
		return WalkResult{}, err
	}
	root, err := f.openRoot(false)
	if err != nil {
		return WalkResult{}, err
	}
	defer root.Close()
	st, err := root.Stat(rel)
	if err != nil {
		return WalkResult{}, mapRootErr(err)
	}
	if !st.IsDir() {
		return WalkResult{}, fmt.Errorf("execenv: %s is not a directory", t.DisplayPath)
	}
	base := path.Clean(rel)
	rootPath := func(sub string) string {
		if sub == "" {
			return base
		}
		if base == "." {
			return sub
		}
		return base + "/" + sub
	}
	ops := localTreeOps{
		readDir:    func(sub string) ([]fs.DirEntry, error) { return readRootDir(root, rootPath(sub)) },
		lstat:      func(sub string) (fs.FileInfo, error) { return root.Lstat(rootPath(sub)) },
		open:       func(sub string) (io.ReadCloser, error) { return root.Open(rootPath(sub)) },
		mapRootErr: mapRootErr,
	}
	return walkLocalTree(ctx, nil, ops, matchers, spec)
}

func readRootDir(root *os.Root, dirPath string) ([]fs.DirEntry, error) {
	dir, err := root.Open(dirPath)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.ReadDir(-1)
}
