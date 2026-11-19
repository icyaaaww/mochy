package docker

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"

	"github.com/docker/docker/api/types/container"

	"github.com/mochyai/mochy/internal/execenv"
)

var _ execenv.Trees = fsys{}

// Archive is the daemon's archive of t, rooted at t's base name.
func (f fsys) Archive(ctx context.Context, t execenv.Target) (io.ReadCloser, error) {
	rc, _, err := f.w.p.cli.CopyFromContainer(ctx, f.w.id, t.Path)
	if err != nil {
		return nil, f.notExist(ctx, t.Path, err)
	}
	return rc, nil
}

// Extract makes t and hands the archive to the daemon, which unpacks it
// there.
func (f fsys) Extract(ctx context.Context, t execenv.Target, r io.Reader) error {
	res, err := f.w.p.sh(ctx, f.w.id, mkdirScript, nil, t.Path)
	if err != nil {
		return err
	}
	if res.code != 0 {
		return fmt.Errorf("docker: create %s: %s", t.DisplayPath, bytes.TrimSpace(res.stderr))
	}
	if err := f.w.p.cli.CopyToContainer(ctx, f.w.id, t.Path, r, container.CopyToContainerOptions{}); err != nil {
		return fmt.Errorf("docker: copy into %s: %w", t.DisplayPath, classify(err))
	}
	return nil
}

// Walk lists t's regular files with one helper call: sizes from stat, and
// SHA-256 from sha256sum when the image has it.
func (f fsys) Walk(ctx context.Context, t execenv.Target) ([]execenv.TreeFile, error) {
	res, err := f.w.p.sh(ctx, f.w.id, walkScript, nil, t.Path)
	if err != nil {
		return nil, err
	}
	switch {
	case res.code == 3:
		return nil, nil
	case res.code != 0:
		return nil, fmt.Errorf("docker: list %s: %s", t.DisplayPath, bytes.TrimSpace(res.stderr))
	case res.truncated:
		return nil, fmt.Errorf("docker: list %s: listing over %d bytes", t.DisplayPath, f.w.p.cfg.MaxOutputBytes)
	}
	return parseWalk(string(res.stdout)), nil
}

// walkSep parts walkScript's sizes from its sums.
const walkSep = "--mochy-sums--"

// mkdirScript $1=dir creates dir and its parents.
const mkdirScript = `mkdir -p -- "$1"`

// walkScript $1=dir prints "SIZE ./REL" per regular file, walkSep, then
// sha256sum's "HEX  ./REL" lines when it exists; a missing dir exits 3.
const walkScript = `cd -- "$1" 2>/dev/null || exit 3
find . -type f -exec stat -c '%s %n' {} + 2>/dev/null
echo ` + walkSep + `
if command -v sha256sum >/dev/null 2>&1; then find . -type f -exec sha256sum {} + 2>/dev/null; fi
exit 0
`

// parseWalk reads walkScript's output; a line it cannot read is skipped,
// so its file is merely not known to match.
func parseWalk(out string) []execenv.TreeFile {
	sizes, sums, _ := strings.Cut(out, walkSep+"\n")
	var files []execenv.TreeFile
	index := map[string]int{}
	for line := range strings.SplitSeq(sizes, "\n") {
		n, name, ok := strings.Cut(line, " ")
		size, err := strconv.ParseInt(n, 10, 64)
		rel, inside := walkRel(name)
		if !ok || err != nil || !inside {
			continue
		}
		index[rel] = len(files)
		files = append(files, execenv.TreeFile{Rel: rel, Size: size})
	}
	for line := range strings.SplitSeq(sums, "\n") {
		if len(line) < 66 || line[64] != ' ' {
			continue
		}
		sum, err := hex.DecodeString(line[:64])
		rel, inside := walkRel(strings.TrimPrefix(line[65:], " "))
		if i, ok := index[rel]; err == nil && inside && ok {
			files[i].SHA256 = sum
		}
	}
	return files
}

// walkRel is find's "./a/b" as "a/b".
func walkRel(name string) (string, bool) {
	rel, ok := strings.CutPrefix(name, "./")
	if !ok || rel == "" {
		return "", false
	}
	return path.Clean(rel), true
}
