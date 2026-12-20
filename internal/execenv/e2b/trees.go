package e2b

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
)

var _ execenv.Trees = fsys{}

// Archive streams t as a tar archive rooted at t's base name.
func (f fsys) Archive(ctx context.Context, t execenv.Target) (io.ReadCloser, error) {
	conn, err := f.w.p.connFor(ctx, f.w.id)
	if err != nil {
		return nil, err
	}
	if _, err := f.w.p.envdStat(ctx, conn, t.Path); err != nil {
		return nil, err
	}
	parent := path.Dir(t.Path)
	base := path.Base(t.Path)
	if t.Path == "/" {
		parent, base = "/", "."
	}
	stream, err := f.w.p.envdOpenStream(ctx, conn, "/process.Process/Start", envdStartReq{
		Process: envdProcessConfig{
			Cmd:  "tar",
			Args: []string{"-cf", "-", "-C", parent, base},
		},
	})
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	go func() {
		defer stream.Close()
		defer func() {
			if r := recover(); r != nil {
				pw.CloseWithError(fmt.Errorf("e2b: archive panic: %v", r))
			}
		}()
		var errBuf limitedWriter
		errBuf.max = 4 << 10
		for {
			ev, err := stream.Next()
			if errors.Is(err, io.EOF) {
				pw.Close()
				return
			}
			if err != nil {
				pw.CloseWithError(err)
				return
			}
			if ev.Data != nil {
				if ev.Data.Stdout != "" {
					raw, derr := base64.StdEncoding.DecodeString(ev.Data.Stdout)
					if derr != nil {
						pw.CloseWithError(derr)
						return
					}
					if _, werr := pw.Write(raw); werr != nil {
						return
					}
				}
				if ev.Data.Stderr != "" {
					if raw, derr := base64.StdEncoding.DecodeString(ev.Data.Stderr); derr == nil {
						_, _ = errBuf.Write(raw) // limitedWriter never returns an error
					}
				}
			}
			if ev.End != nil && ev.End.ExitCode != 0 {
				pw.CloseWithError(fmt.Errorf("e2b: archive %s: tar exit %d: %s", t.DisplayPath, ev.End.ExitCode, strings.TrimSpace(errBuf.buf.String())))
				return
			}
		}
	}()
	return pr, nil
}

// Extract creates t and unpacks the tar stream r into it.
func (f fsys) Extract(ctx context.Context, t execenv.Target, r io.Reader) error {
	conn, err := f.w.p.connFor(ctx, f.w.id)
	if err != nil {
		return err
	}
	tmpTar := recBase + "/extract-" + randomHex(8) + ".tar"
	if _, err := f.w.p.sh(ctx, conn, `mkdir -p -- "$1" "$2"`, nil, recBase, t.Path); err != nil {
		return err
	}
	if err := f.w.p.envdWriteFile(ctx, conn, tmpTar, r); err != nil {
		return err
	}
	res, err := f.w.p.sh(ctx, conn, `tar -xf "$1" -C "$2"; rc=$?; rm -f -- "$1"; exit $rc`, nil, tmpTar, t.Path)
	if err != nil {
		return err
	}
	if res.code != 0 {
		return fmt.Errorf("e2b: extract %s: %s", t.DisplayPath, bytes.TrimSpace(res.stderr))
	}
	return nil
}

// Walk lists regular files below t in deterministic name-sorted depth-first
// order without following symlinks, filtering by spec.MatchRegex and enforcing
// spec.MaxMatches / spec.MaxBytes. When spec.HashUpTo > 0, matched entries at
// or below HashUpTo are hashed in a second pass.
func (f fsys) Walk(ctx context.Context, t execenv.Target, spec execenv.WalkSpec) (execenv.WalkResult, error) {
	matchers, err := execenv.CompileWalkRegex(spec.MatchRegex)
	if err != nil {
		return execenv.WalkResult{}, err
	}
	conn, err := f.w.p.connFor(ctx, f.w.id)
	if err != nil {
		return execenv.WalkResult{}, err
	}
	maxBytes := spec.MaxBytes
	if maxBytes <= 0 {
		maxBytes = int64(f.w.p.cfg.MaxOutputBytes)
	}
	strictArg := ""
	if spec.FailOnUnreadable {
		strictArg = "1"
	}
	res, err := f.w.p.sh(ctx, conn, walkStatScript, nil, t.Path, strictArg)
	if err != nil {
		return execenv.WalkResult{}, err
	}
	switch res.code {
	case 0:
	case 3:
		return execenv.WalkResult{}, fmt.Errorf("e2b: %s: %w", t.DisplayPath, fs.ErrNotExist)
	case 4:
		return execenv.WalkResult{}, fmt.Errorf("e2b: %s is not a directory", t.DisplayPath)
	default:
		return execenv.WalkResult{}, fmt.Errorf("e2b: walk %s: %s", t.DisplayPath, bytes.TrimSpace(res.stderr))
	}

	var (
		entries   []execenv.WalkEntry
		usedBytes int64
		truncated = res.truncated
	)
	for rec := range bytes.SplitSeq(res.stdout, []byte{0}) {
		e, ok := parseWalkStatRecord(rec)
		if !ok || !execenv.MatchWalkRegex(matchers, e.Rel) {
			continue
		}
		if spec.MaxMatches > 0 && len(entries) >= spec.MaxMatches {
			truncated = true
			break
		}
		eb := execenv.WalkEntryBytes(e.Rel)
		if maxBytes > 0 && usedBytes+eb > maxBytes {
			truncated = true
			break
		}
		usedBytes += eb
		entries = append(entries, e)
	}
	slices.SortFunc(entries, func(a, b execenv.WalkEntry) int {
		return compareDFSRel(a.Rel, b.Rel)
	})
	out := execenv.WalkResult{Entries: entries, Truncated: truncated}
	if spec.HashUpTo > 0 && len(out.Entries) > 0 {
		hashTrunc, herr := f.hashMatched(ctx, conn, t.Path, out.Entries, spec.HashUpTo)
		if herr != nil {
			return execenv.WalkResult{}, herr
		}
		if hashTrunc {
			out.Truncated = true
		}
	}
	return out, nil
}

func (f fsys) hashMatched(ctx context.Context, conn sandboxConn, dir string, entries []execenv.WalkEntry, hashUpTo int64) (bool, error) {
	index := make(map[string]int)
	var stdin bytes.Buffer
	for i, e := range entries {
		if e.Size > hashUpTo {
			continue
		}
		index[e.Rel] = i
		stdin.WriteString("./")
		stdin.WriteString(e.Rel)
		stdin.WriteByte(0)
	}
	if stdin.Len() == 0 {
		return false, nil
	}
	res, err := f.w.p.sh(ctx, conn, walkHashScript, stdin.Bytes(), dir)
	if err != nil {
		return false, err
	}
	for rec := range bytes.SplitSeq(res.stdout, []byte{0}) {
		if rel, sum, ok := parseWalkHashRecord(rec); ok {
			if idx, found := index[rel]; found {
				entries[idx].SHA256 = sum
			}
		}
	}
	return res.truncated, nil
}

func compareDFSRel(a, b string) int {
	for {
		as, ar, ahas := strings.Cut(a, "/")
		bs, br, bhas := strings.Cut(b, "/")
		if c := strings.Compare(as, bs); c != 0 {
			return c
		}
		if !ahas && !bhas {
			return 0
		}
		if !ahas {
			return -1
		}
		if !bhas {
			return 1
		}
		a, b = ar, br
	}
}

const walkStatScript = `[ -e "$1" ] || exit 3
[ -d "$1" ] || exit 4
cd -- "$1" 2>/dev/null || exit 1
if stat --printf='' . >/dev/null 2>&1; then
  if [ -n "$2" ]; then
    find . -type f -exec stat --printf='%s %Y %n\0' -- {} +
    exit $?
  fi
  find . -type f -exec stat --printf='%s %Y %n\0' -- {} + 2>/dev/null
else
  if [ -n "$2" ]; then
    find . -type f -exec sh -c 'for p; do st=$(stat -c "%s %Y" -- "$p" 2>/dev/null || stat -f "%z %m" -- "$p" 2>/dev/null) || continue; printf "%s %s\0" "$st" "$p"; done' sh {} +
    exit $?
  fi
  find . -type f -exec sh -c 'for p; do st=$(stat -c "%s %Y" -- "$p" 2>/dev/null || stat -f "%z %m" -- "$p" 2>/dev/null) || continue; printf "%s %s\0" "$st" "$p"; done' sh {} + 2>/dev/null
fi
exit 0
`

const walkHashScript = `cd -- "$1" 2>/dev/null || exit 1
if command -v sha256sum >/dev/null 2>&1; then
  if sha256sum -z /dev/null >/dev/null 2>&1; then
    xargs -0 sha256sum -z -- 2>/dev/null
  else
    xargs -0 sh -c 'for p; do sum=$(sha256sum -- "$p" 2>/dev/null) || continue; h=${sum%% *}; printf "%s %s\0" "${h#\\}" "$p"; done' sh 2>/dev/null
  fi
elif command -v shasum >/dev/null 2>&1; then
  xargs -0 sh -c 'for p; do sum=$(shasum -a 256 -- "$p" 2>/dev/null) || continue; h=${sum%% *}; printf "%s %s\0" "${h#\\}" "$p"; done' sh 2>/dev/null
fi
exit 0
`

func parseWalkStatRecord(rec []byte) (execenv.WalkEntry, bool) {
	if len(rec) == 0 {
		return execenv.WalkEntry{}, false
	}
	s := string(rec)
	sizeStr, rest, ok := strings.Cut(s, " ")
	if !ok {
		return execenv.WalkEntry{}, false
	}
	mtimeStr, name, ok := strings.Cut(rest, " ")
	if !ok {
		return execenv.WalkEntry{}, false
	}
	size, err1 := strconv.ParseInt(sizeStr, 10, 64)
	mtime, err2 := strconv.ParseInt(mtimeStr, 10, 64)
	rel, inside := walkRel(name)
	if err1 != nil || err2 != nil || !inside {
		return execenv.WalkEntry{}, false
	}
	return execenv.WalkEntry{Rel: rel, Size: size, ModTime: time.Unix(mtime, 0)}, true
}

func parseWalkHashRecord(rec []byte) (string, []byte, bool) {
	if len(rec) == 0 {
		return "", nil, false
	}
	s := string(rec)
	hexStr, rest, ok := strings.Cut(s, " ")
	hexStr = strings.TrimPrefix(hexStr, `\`)
	if !ok || len(hexStr) != 64 {
		return "", nil, false
	}
	name := rest
	if !strings.HasPrefix(name, "./") && len(name) > 1 && (name[0] == ' ' || name[0] == '*') {
		name = name[1:]
	}
	sum, err := hex.DecodeString(hexStr)
	rel, inside := walkRel(name)
	if err != nil || !inside {
		return "", nil, false
	}
	return rel, sum, true
}

func walkRel(name string) (string, bool) {
	rel, ok := strings.CutPrefix(name, "./")
	if !ok || rel == "" {
		return "", false
	}
	return path.Clean(rel), true
}
