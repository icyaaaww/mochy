package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/resourceuri"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// Names of the file tools, as Claude Code names them.
const (
	ToolReadFile  = domain.ToolRead
	ToolWriteFile = domain.ToolWrite
	ToolEditFile  = domain.ToolEdit
)

// errNotNativePath refuses a resource reference where a tool takes only a
// native path of the environment.
var errNotNativePath = errors.New("this takes a native path of the environment, not a space:/ or attachment:/ reference")

// worldPath is path as a native path of the World.
func worldPath(path string) (string, error) {
	p, err := resourceuri.Parse(path)
	switch {
	case err != nil:
		return "", err
	case p.Kind != resourceuri.KindPath:
		return "", errNotNativePath
	}
	return p.Path, nil
}

func worldFS(sc toolrt.Scope) (execenv.FS, error) {
	if !hasWorld(sc.World) {
		return nil, domain.ErrNeedsWorld
	}
	return sc.World.FS(), nil
}

// worldFile is a resolved path of the call's World and the world's key.
type worldFile struct {
	fs    execenv.FS
	t     execenv.Target
	world string
	run   kernel.RunID
	op    *fileOp
	// commit publishes this file's writes under the run's commit check.
	commit func(ctx context.Context, publish func() error) error
}

// openWorldFile resolves path, checks the run's PathPolicy for op, and takes
// its operation lock; the caller calls unlock. The key is read after Resolve,
// which opens a lazy world. It never triggers BeginRead (only Read's content
// delivery entry point does).
func openWorldFile(ctx context.Context, sc toolrt.Scope, path string, opKind toolrt.PathOp) (worldFile, func(), error) {
	f, _, unlock, err := openWorldFileInternal(ctx, sc, path, opKind, false, nil)
	return f, unlock, err
}

// openWorldFileWithRead resolves path, checks the run's PathPolicy for opKind,
// invokes PathPolicy.BeginRead before taking lockFile, and takes the path's
// operation lock.
func openWorldFileWithRead(ctx context.Context, sc toolrt.Scope, path string, opKind toolrt.PathOp, clock kernel.Clock) (worldFile, func(context.Context, time.Time), func(), error) {
	return openWorldFileInternal(ctx, sc, path, opKind, opKind == toolrt.PathRead, clock)
}

func openWorldFileInternal(ctx context.Context, sc toolrt.Scope, path string, opKind toolrt.PathOp, observeRead bool, clock kernel.Clock) (worldFile, func(context.Context, time.Time), func(), error) {
	if !sc.PathPolicy.AllowsSpace(toolrt.PathSpaceWorld) {
		return worldFile{}, nil, nil, fmt.Errorf("%w: world paths are outside run policy", toolrt.ErrPathDenied)
	}
	fsys, err := worldFS(sc)
	if err != nil {
		return worldFile{}, nil, nil, err
	}
	t, err := fsys.Resolve(ctx, path)
	if err != nil {
		return worldFile{}, nil, nil, err
	}
	if err := sc.PathPolicy.Check(toolrt.PathSpaceWorld, opKind, t.Path); err != nil {
		return worldFile{}, nil, nil, err
	}
	world := worldKey(sc.World)
	var finish func(context.Context, time.Time)
	if observeRead {
		var startedAt time.Time
		if clock != nil {
			startedAt = clock.Now()
		}
		finish = sc.PathPolicy.BeginReadCall(ctx, toolrt.ReadEvent{
			Space:     toolrt.PathSpaceWorld,
			WorldKey:  world,
			Target:    t.Path,
			StartedAt: startedAt,
		})
	}
	ev := toolrt.WriteCommit{Space: toolrt.PathSpaceWorld, WorldKey: world, Target: t.Path}
	f := worldFile{fs: fsys, t: t, world: world, run: sc.Run,
		commit: func(ctx context.Context, publish func() error) error {
			return sc.PathPolicy.CommitAround(ctx, ev, publish)
		}}
	op, unlock := lockFile(f.world, t.Path)
	f.op = op
	return f, finish, unlock, nil
}

// state is a FileState of the file at version v.
func (f worldFile) state(v execenv.Version) *tool.FileState {
	return &tool.FileState{World: f.world, Path: domain.CleanPath(f.t.Path), Version: string(v)}
}

// witness is the baseline the model can see for the file.
func (f worldFile) witness(sc toolrt.Scope) (tool.FileState, error) {
	return domain.Witness(sc.Files, f.world, f.t.Path)
}

// writeBaseOf is the version a Write or Edit must find for (world, p): the
// witness's, or, when a sibling call of the same run already wrote the file
// from that version under op's lock, the version that sibling wrote.
func writeBaseOf(sc toolrt.Scope, world, p string, run kernel.RunID, op *fileOp) (tool.FileState, error) {
	w, err := domain.Witness(sc.Files, world, p)
	if err == nil && op.last.run == run && op.last.from == w.Version {
		w.Version = op.last.to
	}
	return w, err
}

// recordWrite records a write from base under op's lock; a failed one clears
// the record, since what the file holds is no longer known.
func recordWrite(op *fileOp, run kernel.RunID, base tool.FileState, s *tool.FileState, err error) {
	prev := op.last
	op.last = fileWrite{}
	if err != nil || s == nil || s.Invalid {
		return
	}
	from := base.Version
	if prev.run == run && prev.to == from {
		from = prev.from // the chain still starts at the siblings' witness
	}
	op.last = fileWrite{run: run, from: from, to: s.Version}
}

// writeBase is the version a Write or Edit must find: the witness's, or,
// when a sibling call of the same run already wrote the file from that
// version under this lock, the version that sibling wrote.
func (f worldFile) writeBase(sc toolrt.Scope) (tool.FileState, error) {
	return writeBaseOf(sc, f.world, f.t.Path, f.run, f.op)
}

// wrote records a write from base under the lock; a failed one clears the
// record, since what the file holds is no longer known.
func (f worldFile) wrote(base tool.FileState, s *tool.FileState, err error) {
	recordWrite(f.op, f.run, base, s, err)
}

// stat describes the file; exists is false for a missing one.
func (f worldFile) stat(ctx context.Context) (info execenv.Info, exists bool, err error) {
	info, err = f.fs.Stat(ctx, f.t)
	if errors.Is(err, fs.ErrNotExist) {
		return execenv.Info{}, false, nil
	}
	return info, err == nil, err
}

// readRaw reads the whole file, up to MaxFileBytes+1 bytes, and its
// version; exists is false for a missing file.
func (f worldFile) readRaw(ctx context.Context) (b []byte, v execenv.Version, exists bool, err error) {
	b, v, err = execenv.ReadFile(ctx, f.fs, f.t, domain.MaxFileBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", false, nil
	}
	return b, v, err == nil, err
}

// notExist is the missing-file error: the working directory and a
// similarly named file of the same directory, when there is one.
func (f worldFile) notExist(ctx context.Context) error {
	cwd := "."
	if t, err := f.fs.Resolve(ctx, "."); err == nil {
		cwd = t.Path
	}
	dir := path.Dir(f.t.DisplayPath)
	suggestion := ""
	if t, err := f.fs.Resolve(ctx, dir); err == nil {
		if ents, err := f.fs.ReadDir(ctx, t); err == nil {
			names := make([]string, 0, len(ents))
			for _, e := range ents {
				names = append(names, e.Name)
			}
			if n := domain.SimilarName(path.Base(f.t.DisplayPath), names); n != "" {
				suggestion = path.Join(dir, n)
			}
		}
	}
	return domain.FileNotExistError(cwd, suggestion)
}
