package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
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
// hashed; a pulled object that cannot be read or is too large is counted
// and skipped, a failed write into the world fails the pull; any failed
// upload fails the push.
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

// maxListBytes bounds a listing the world gives one directory at a time,
// counted as the old client's listing did (path plus an entry's overhead).
const (
	maxListBytes  = 4 << 20
	listEntrySize = 64
)

var errListTooLarge = errors.New("too many files to list in one result")

// worldFS opens the call's FS.
func (x *transfer) worldFS() error {
	fsys, err := worldFS(x.sc)
	x.fs = fsys
	return err
}

// walkDirs lists the regular files below dir one directory at a time, by
// path relative to dir; symbolic links are not followed and a missing dir
// lists empty. A listing that does not fit fails rather than coming back
// partial: a diff against it would skip files.
func (x *transfer) walkDirs(dir execenv.Target) (map[string]localFile, error) {
	out := map[string]localFile{}
	size := 0
	var walk func(t execenv.Target, rel string) error
	walk = func(t execenv.Target, rel string) error {
		infos, err := x.fs.ReadDir(x.ctx, t)
		if err != nil {
			return err
		}
		for _, in := range infos {
			r := domain.JoinCloud(rel, in.Name)
			switch {
			case in.IsDir:
				if err := walk(child(t, in.Name), r); err != nil {
					return err
				}
			case in.Mode.IsRegular():
				if size += listEntrySize + len(r); size > maxListBytes {
					return errListTooLarge
				}
				out[r] = localFile{t: child(t, in.Name), size: in.Size}
			}
		}
		return nil
	}
	err := walk(dir, "")
	if errors.Is(err, fs.ErrNotExist) && len(out) == 0 {
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list local files: %w", err)
	}
	return out, nil
}

// child is the target rel below t. A slash separates segments in every
// world: user machines on Windows take it too.
func child(t execenv.Target, rel string) execenv.Target {
	join := func(a string) string { return strings.TrimRight(a, "/") + "/" + rel }
	return execenv.Target{Path: join(t.Path), DisplayPath: join(t.DisplayPath)}
}

// readLocal reads a whole local file, refusing one over the size limit.
func (x *transfer) readLocal(t execenv.Target) ([]byte, error) {
	limit := x.d.MaxFileSize
	if limit <= 0 {
		limit = 1<<63 - 2
	}
	data, _, err := execenv.ReadFile(x.ctx, x.fs, t, limit)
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
		data, err := x.readLocal(l.t)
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

// readRemote reads a whole cloud file, refusing more than the limit.
func (x *transfer) readRemote(ctx context.Context, p filesdomain.Path) ([]byte, error) {
	_, rc, err := x.d.Space.Read(ctx, x.sc.Owner, p, 0, -1)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	limit := x.d.MaxFileSize
	if limit <= 0 {
		return io.ReadAll(rc)
	}
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = fmt.Errorf("%w: %s", filesdomain.ErrTooLarge, p)
	}
	return data, err
}
