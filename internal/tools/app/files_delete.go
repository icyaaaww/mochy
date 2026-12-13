package app

import (
	"context"
	"errors"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/execenv"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/resourceuri"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
)

type deleteArgs struct {
	FilePath string `json:"file_path"`
}

const deleteDesc = `Deletes a single existing file from the active environment.

Usage:
- Deletes only a single file (never directories, globs, or recursively).
- A Read, Edit, or Write of the file must remain in the current context. If the file changed since then, Delete fails; Read it again first.`

func deleteFile(cloud CloudSpace) toolrt.Tool {
	return fileTool{
		info: info(ToolDeleteFile, deleteDesc, map[string]*schema.ParameterInfo{
			"file_path": str("The absolute path to the file to delete (must be absolute, not relative)"),
		}, "file_path"),
		traits: tool.Traits{
			Idempotent:     tool.No,
			Yieldable:      tool.No,
			ConcurrentSafe: tool.No,
			Group:          GroupFS,
			Needs:          tool.Needs{},
		},
		run: textOnly(func(ctx context.Context, sc toolrt.Scope, args string) (string, *tool.FileState, error) {
			var a deleteArgs
			if err := decode(args, &a); err != nil {
				return "", nil, err
			}
			if a.FilePath == "" {
				return "", nil, domain.ErrNoFilePath
			}
			ref, err := writeRef(a.FilePath)
			if err != nil {
				return "", nil, err
			}
			if ref.Kind == resourceuri.KindSpace {
				return deleteCloud(ctx, cloud, sc, a.FilePath, ref)
			}
			f, _, exists, unlock, err := openWritable(ctx, sc, ref.Path)
			if err != nil {
				return "", nil, err
			}
			defer unlock()
			return f.remove(ctx, sc, exists)
		}),
	}
}

func (f worldFile) remove(ctx context.Context, sc toolrt.Scope, exists bool) (string, *tool.FileState, error) {
	if !exists {
		return "", nil, f.notExist(ctx)
	}
	w, err := f.writeBase(sc)
	if err != nil {
		return "", nil, err
	}
	err = f.fs.Remove(execenv.WithCommitCheck(ctx, f.commit), f.t, execenv.IfVersion(execenv.Version(w.Version)))
	switch {
	case err == nil:
		s := f.state("")
		s.Invalid = true
		f.wrote(w, s, nil)
		return "File deleted successfully: " + f.t.DisplayPath, s, nil
	case conflict(err):
		return "", nil, errModified
	case errors.Is(err, toolrt.ErrPathDenied):
		return "", nil, err
	}
	s := f.state("")
	s.Invalid = true
	ncErr := &domain.NotConfirmedError{Delete: true, Path: f.t.DisplayPath, Err: err}
	f.wrote(w, s, ncErr)
	return "", s, ncErr
}

func deleteCloud(ctx context.Context, space CloudSpace, sc toolrt.Scope, display string, ref resourceuri.Parsed) (string, *tool.FileState, error) {
	f, unlock, err := openCloudFile(ctx, space, sc, display, ref, false)
	if err != nil {
		return "", nil, err
	}
	defer unlock()
	v, exists, err := f.stat(ctx)
	if err != nil {
		return "", nil, err
	}
	if !exists {
		return "", nil, f.notExist()
	}
	w, err := f.writeBase(sc)
	if err != nil {
		return "", nil, err
	}
	if w.Version != string(v.Token) {
		return "", nil, errModified
	}
	check := f.policy.CheckCommitFunc(toolrt.WriteCommit{Space: toolrt.PathSpaceCloud, Target: f.path.String()})
	err = f.space.DeleteExpected(ctx, f.owner, f.path, filesdomain.EntryToken(w.Version), check)
	switch {
	case err == nil:
		s := f.state("")
		s.Invalid = true
		f.wrote(w, s, nil)
		return "File deleted successfully: " + f.display, s, nil
	case errors.Is(err, filesdomain.ErrVersionConflict), errors.Is(err, filesdomain.ErrNotFound):
		return "", nil, errModified
	case cloudPutRefused(err):
		return "", nil, err
	}
	s := f.state("")
	s.Invalid = true
	ncErr := &domain.NotConfirmedError{Delete: true, Path: f.display, Err: err}
	f.wrote(w, s, ncErr)
	return "", s, ncErr
}
