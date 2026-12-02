package app

import (
	"strings"
	"sync"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// cloudWorldPrefix distinguishes a cloud-space FileState.World ("space:<id>")
// from an execenv.World Ref ("<provider>:<handle>").
const cloudWorldPrefix = "space:"

func cloudWorldKey(spaceID string) string { return cloudWorldPrefix + spaceID }

func isCloudWorld(world string) bool { return strings.HasPrefix(world, cloudWorldPrefix) }

// worldKey names a world in a FileState: the Ref that reopens it, or ""
// for a world that is not addressable.
func worldKey(w execenv.World) string {
	r := w.Ref()
	if r == (execenv.Ref{}) {
		return ""
	}
	return r.Provider + ":" + r.Handle
}

// refOf parses a worldKey; provider ids hold no colon.
func refOf(key string) (execenv.Ref, bool) {
	p, h, ok := strings.Cut(key, ":")
	return execenv.Ref{Provider: p, Handle: h}, ok
}

// fileOp is one path's operation lock. last is the newest write made
// under it, kept while the entry lives: calls of one round run in
// parallel on the same snapshot of what the model sees, so a sibling's
// write is not in their read witness yet.
type fileOp struct {
	mu   sync.Mutex
	refs int
	last fileWrite
}

// fileWrite records that run wrote the file from version from to to.
type fileWrite struct {
	run      kernel.RunID
	from, to string
}

// fileOps serialises the file tools' operations on one (world, path),
// with the state each records, across every tool instance in the
// process. Other processes meet only at the write's IfVersion guard.
var fileOps = struct {
	sync.Mutex
	m map[string]*fileOp
}{m: map[string]*fileOp{}}

// lockFile holds the path's operation lock until the returned func is
// called; the entry is dropped with its last holder.
func lockFile(world, path string) (*fileOp, func()) {
	key := world + "\x00" + domain.CleanPath(path)
	fileOps.Lock()
	op := fileOps.m[key]
	if op == nil {
		op = &fileOp{}
		fileOps.m[key] = op
	}
	op.refs++
	fileOps.Unlock()
	op.mu.Lock()
	return op, func() {
		op.mu.Unlock()
		fileOps.Lock()
		if op.refs--; op.refs == 0 {
			delete(fileOps.m, key)
		}
		fileOps.Unlock()
	}
}

// seenFiles is the text of the version of each file a file tool last read
// or wrote in this process, so an Edit over an external change can show
// the model what changed since it saw the file. Keyed by (world, path) and
// matched on the version, the content's hash, it holds at most
// maxSeenFiles files, the oldest dropped first; a file not here, as after
// a restart or on another process, is one whose changes are not shown.
var seenFiles = struct {
	sync.Mutex
	m     map[string]seenFile
	order []string
}{m: map[string]seenFile{}}

const maxSeenFiles = 256

type seenFile struct {
	version string
	text    domain.SeenText
}

// recordSeen remembers that (world, p) holds normalized text at version.
func recordSeen(world, p, version, text string) {
	key := world + "\x00" + domain.CleanPath(p)
	seenFiles.Lock()
	defer seenFiles.Unlock()
	if _, ok := seenFiles.m[key]; !ok {
		if len(seenFiles.order) == maxSeenFiles {
			delete(seenFiles.m, seenFiles.order[0])
			seenFiles.order = seenFiles.order[1:]
		}
		seenFiles.order = append(seenFiles.order, key)
	}
	seenFiles.m[key] = seenFile{version: version, text: domain.Seen(text)}
}

// lookupSeen returns the text recorded for (world, p) at version, nil when
// absent.
func lookupSeen(world, p, version string) *domain.SeenText {
	seenFiles.Lock()
	defer seenFiles.Unlock()
	s, ok := seenFiles.m[world+"\x00"+domain.CleanPath(p)]
	if !ok || version == "" || s.version != version {
		return nil
	}
	return &s.text
}

// saw records that the file holds text, normalized, at version v.
func (f worldFile) saw(v execenv.Version, text string) {
	recordSeen(f.world, f.t.Path, string(v), text)
}

// seenAt is the text recorded for the file at version v, nil when there is
// none.
func (f worldFile) seenAt(v string) *domain.SeenText {
	return lookupSeen(f.world, f.t.Path, v)
}
