package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"strings"
	"sync"

	"github.com/mochyai/mochy/internal/execenv"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// A transfer moves files between the call's world and the owner's cloud
// space. A world whose FS moves trees (execenv.Trees) streams the whole
// tree as one tar archive; any other moves files one at a time, in
// batches. Both decide alike: a file is unchanged when its size and
// SHA-256 match, a local file the listing did not hash being read and
// hashed; a pulled object that cannot be read or is too large is counted,
// logged and skipped. A failed write into the world fails the pull; any
// failed upload fails the push. A panic in external code fails the
// transfer, never the process.
type transfer struct {
	ctx      context.Context
	d        CloudDeps
	sc       toolrt.Scope
	fs       execenv.FS
	stats    syncStats
	progress *progress
}

func newTransfer(ctx context.Context, d CloudDeps, sc toolrt.Scope) *transfer {
	return &transfer{ctx: ctx, d: d, sc: sc}
}

// syncStats are the per-file results; record keeps the first MaxDetails.
type syncStats struct {
	mu                        sync.Mutex
	added, updated, unchanged int
	errors                    int
	details                   []string
}

func (s *syncStats) record(isUpdate bool, detail string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if isUpdate {
		s.updated++
	} else {
		s.added++
	}
	if len(s.details) < domain.MaxDetails {
		s.details = append(s.details, detail)
	}
}

func (s *syncStats) fail() {
	s.mu.Lock()
	s.errors++
	s.mu.Unlock()
}

func (s *syncStats) same() {
	s.mu.Lock()
	s.unchanged++
	s.mu.Unlock()
}

// localFile is a file of the world: its size, and its SHA-256 when known.
type localFile struct {
	t    execenv.Target
	size int64
	sum  []byte
}

// maxListBytes bounds a subtree listing returned by FS.Walk.
const maxListBytes = 4 << 20

var errListTooLarge = errors.New("too many files to list in one result")

// resolve opens the call's FS, resolves p, and refreshes x.fs so it exposes
// the opened world's concrete capabilities (such as execenv.Trees).
func (x *transfer) resolve(p string) (execenv.Target, error) {
	fsys, err := worldFS(x.sc)
	if err != nil {
		return execenv.Target{}, err
	}
	t, err := fsys.Resolve(x.ctx, p)
	if err != nil {
		return execenv.Target{}, err
	}
	x.fs = x.sc.World.FS()
	return t, nil
}

// hashLimit is the largest local file size walkLocal hashes inline; files above
// the configured transfer limit are skipped or rejected by size before hashing.
func (x *transfer) hashLimit() int64 {
	if x.d.MaxFileSize > 0 {
		return x.d.MaxFileSize
	}
	return math.MaxInt64
}

// walkLocal lists the regular files below dir via FS.Walk, hashing files up to
// hashUpTo bytes when > 0. Symbolic links are not followed and a missing dir
// lists empty. Callers that diff against the listing must reject truncated
// results and pass failOnUnreadable=true so unreadable subdirectories are
// never silently treated as absent.
func (x *transfer) walkLocal(dir execenv.Target, hashUpTo int64, failOnUnreadable bool) (map[string]localFile, bool, error) {
	res, err := x.fs.Walk(x.ctx, dir, execenv.WalkSpec{
		HashUpTo:         hashUpTo,
		MaxBytes:         maxListBytes,
		FailOnUnreadable: failOnUnreadable,
	})
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]localFile{}, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("list local files: %w", err)
	}
	out := make(map[string]localFile, len(res.Entries))
	for _, e := range res.Entries {
		out[e.Rel] = localFile{t: child(dir, e.Rel), size: e.Size, sum: e.SHA256}
	}
	return out, res.Truncated, nil
}

// child is the target rel below t. A slash separates segments in every
// world: user machines on Windows take it too.
func child(t execenv.Target, rel string) execenv.Target {
	join := func(a string) string { return strings.TrimRight(a, "/") + "/" + rel }
	return execenv.Target{Path: join(t.Path), DisplayPath: join(t.DisplayPath)}
}

// readLocal reads a whole local file, refusing one over the size limit.
func (x *transfer) readLocal(ctx context.Context, t execenv.Target) ([]byte, error) {
	limit := x.d.MaxFileSize
	if limit <= 0 {
		limit = 1<<63 - 2
	}
	data, _, err := execenv.ReadFile(ctx, x.fs, t, limit)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", t.DisplayPath, err)
	}
	if int64(len(data)) > limit {
		return nil, domain.FileTooLargeTransfer(t.DisplayPath, int64(len(data)), x.d.MaxFileSize)
	}
	return data, nil
}

// sameAs reports whether the local file holds the remote content: the
// size first, then the SHA-256, read and computed when the listing gave
// none. A file that cannot be read is not the same.
func (x *transfer) sameAs(l localFile, remote filesdomain.EntryView) bool {
	if l.size != remote.Size {
		return false
	}
	sum := l.sum
	if sum == nil {
		data, err := x.readLocal(x.ctx, l.t)
		if err != nil {
			return false
		}
		s := sha256.Sum256(data)
		sum = s[:]
	}
	return bytes.Equal(sum, remote.Hash[:])
}

// tooLarge reports a size over the configured limit.
func (x *transfer) tooLarge(size int64) bool { return x.d.MaxFileSize > 0 && size > x.d.MaxFileSize }

// readRemote reads a whole cloud file, refusing more than the limit. The
// caller names the file.
func (x *transfer) readRemote(ctx context.Context, p filesdomain.Path) ([]byte, error) {
	entry, rc, err := x.d.Space.Read(ctx, x.sc.Owner, p, 0, -1)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	var r io.Reader = rc
	if limit := x.d.MaxFileSize; limit > 0 && limit < math.MaxInt64 {
		r = io.LimitReader(rc, limit+1)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	size := int64(len(data))
	if x.tooLarge(size) {
		return nil, fmt.Errorf("%w: more than %d bytes", filesdomain.ErrTooLarge, x.d.MaxFileSize)
	}
	// Walk may have listed an older version. Read identifies the opened object.
	if size < entry.Size {
		return nil, io.ErrUnexpectedEOF
	}
	if size > entry.Size {
		return nil, fmt.Errorf("cloud file size mismatch: got %d, expected %d", size, entry.Size)
	}
	return data, nil
}
