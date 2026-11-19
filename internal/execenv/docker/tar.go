package docker

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

// maxUnpackFiles bounds the files one archive yields.
const maxUnpackFiles = 10000

// unpackTar extracts the regular files of a tar stream. Symlinks,
// directories and entries whose path leaves the root are skipped; more
// than maxUnpackFiles files, or more than maxTotalBytes in all, fail.
func unpackTar(r io.Reader, maxTotalBytes int64) (map[string][]byte, error) {
	tr := tar.NewReader(r)
	files := make(map[string][]byte)
	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read tar header: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		name := normalizePath(hdr.Name)
		if !isSafePath(name) {
			continue
		}
		if len(files) >= maxUnpackFiles {
			return nil, fmt.Errorf("tar contains more than %d files", maxUnpackFiles)
		}
		if total+hdr.Size > maxTotalBytes {
			return nil, fmt.Errorf("tar extraction exceeds limit of %d bytes", maxTotalBytes)
		}
		data, err := io.ReadAll(io.LimitReader(tr, hdr.Size))
		if err != nil {
			return nil, fmt.Errorf("read file %q: %w", hdr.Name, err)
		}
		total += int64(len(data))
		files[name] = data
	}
}

// normalizePath cleans a path and strips the leading "/".
func normalizePath(p string) string {
	return strings.TrimPrefix(path.Clean(p), "/")
}

// isSafePath is false for a cleaned path that leaves the root.
func isSafePath(p string) bool {
	return p != ".." && !strings.HasPrefix(p, "../")
}
