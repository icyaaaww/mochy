package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/resourceuri"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
)

type writeArgs struct {
	FilePath string `json:"file_path"`
	Content  string `json:"content"`
}

// errAttachmentWrite refuses an attachment reference in Write or Edit: an
// attachment never changes.
var errAttachmentWrite = errors.New("an attachment:/ reference cannot be written; write a space:/ reference or a native path")

// writeRef reads the file_path of Write or Edit: a space reference, or a
// native path of the World.
func writeRef(path string) (resourceuri.Parsed, error) {
	ref, err := resourceuri.Parse(path)
	if err == nil && ref.Kind == resourceuri.KindAttachment {
		err = errAttachmentWrite
	}
	return ref, err
}

// conflict reports a write the guard refused: the file changed, or went
// away, after the version the write was based on.
func conflict(err error) bool {
	return errors.Is(err, execenv.ErrVersionConflict) || errors.Is(err, fs.ErrNotExist)
}

// put writes data under g and records the text written. A write that may
// have landed but was not confirmed returns a NotConfirmedError with an
// Invalid state, which voids every earlier baseline of the file.
func (f worldFile) put(ctx context.Context, data []byte, g execenv.Guard, create bool) (*tool.FileState, error) {
	v, err := f.fs.Write(execenv.WithCommitCheck(ctx, f.commit), f.t, data, g)
	switch {
	case err == nil:
		f.saw(v, domain.NormalizeText(string(data)))
		return f.state(v), nil
	case conflict(err), errors.Is(err, toolrt.ErrPathDenied):
		// A definite refusal: nothing landed, earlier baselines stand.
		return nil, err
	}
	s := f.state("")
	s.Invalid = true
	return s, &domain.NotConfirmedError{Create: create, Path: f.t.DisplayPath, Err: err}
}

func writeDesc(hasSpace bool) string {
	target := "the active environment."
	if hasSpace {
		target = "the active environment or File Space."
	}
	return "Writes a file to " + target + `

Usage:
- This tool will overwrite the existing file if there is one at the provided path.
- For an existing file, a Read, Edit or Write of it must remain in the current context. A partial Read is sufficient. If the file changed on disk since then, Write fails; Read it again first.
- Prefer the Edit tool for modifying existing files — it only sends the diff. Only use this tool to create new files or for complete rewrites.
- NEVER create documentation files (*.md) or README files unless explicitly requested by the User.
- Only use emojis if the user explicitly requests it. Avoid writing emojis to files unless asked.`
}

func writeFile(cloud CloudSpace) toolrt.Tool {
	hasSpace := cloud != nil
	filePathDesc := "Absolute path in the active environment to the file to write."
	if hasSpace {
		filePathDesc = "Absolute path in the active environment or a space:/ path to the file to write."
	}
	return fileTool{
		info: info(ToolWriteFile, writeDesc(hasSpace), map[string]*schema.ParameterInfo{
			"file_path": str(filePathDesc),
			"content":   str("The content to write to the file"),
		}, "file_path", "content"),
		traits: pure(GroupFS, tool.No, tool.Needs{}),
		run: textOnly(func(ctx context.Context, sc toolrt.Scope, args string) (string, *tool.FileState, error) {
			var a writeArgs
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
			perms := fsPerms(sc, cloud)
			if ref.Kind == resourceuri.KindSpace {
				if cloud == nil {
					return "", nil, errCloudUnavailable
				}
				if !perms.AllowSpaceFS {
					return "", nil, errSpaceFSDenied
				}
				return writeCloud(ctx, cloud, sc, a.FilePath, ref, domain.NormalizeText(a.Content))
			}
			if !perms.AllowNativeFS {
				return "", nil, errNativeFSDenied
			}
			f, _, _, unlock, err := openWritable(ctx, sc, ref.Path)
			if err != nil {
				return "", nil, err
			}
			defer unlock()
			return f.write(ctx, sc, domain.NormalizeText(a.Content))
		}),
	}
}

// openWritable resolves a World path for Write or Edit, refuses a
// directory and returns what Stat found.
func openWritable(ctx context.Context, sc toolrt.Scope, filePath string) (worldFile, execenv.Info, bool, func(), error) {
	if filePath == "" {
		return worldFile{}, execenv.Info{}, false, nil, domain.ErrNoFilePath
	}
	f, unlock, err := openWorldFile(ctx, sc, filePath, toolrt.PathWrite)
	if err != nil {
		return worldFile{}, execenv.Info{}, false, nil, err
	}
	info, exists, err := f.stat(ctx)
	if err == nil && exists && info.IsDir {
		err = domain.DirError(f.t.DisplayPath)
	}
	if err != nil {
		unlock()
		return worldFile{}, execenv.Info{}, false, nil, err
	}
	return f, info, exists, unlock, nil
}

// errModified refuses a write whose file moved past the model's baseline.
var errModified = fmt.Errorf("%w %s", domain.ErrModifiedSinceRead, domain.ChangesNotShown)

// write creates a missing file with LF endings, or replaces an existing one
// the model has a baseline of, guarded by its version and keeping its CRLF.
// Content that differs only in line endings is unchanged.
func (f worldFile) write(ctx context.Context, sc toolrt.Scope, content string) (string, *tool.FileState, error) {
	cur, v, exists, err := f.readRaw(ctx)
	if err != nil {
		return "", nil, err
	}
	if !exists {
		warn, err := f.validateWrite(ctx, false, 0, nil, []byte(content))
		if err != nil {
			return "", nil, err
		}
		s, err := f.put(ctx, []byte(content), execenv.CreateIfAbsent(), true)
		if conflict(err) {
			return "", nil, errModified
		}
		if err != nil {
			return "", s, err
		}
		return withNotice("File created successfully at: "+f.t.DisplayPath+domain.FileStateCurrent, warn), s, nil
	}
	w, err := f.witness(sc)
	switch {
	case err != nil:
		return "", nil, err
	case w.Version != string(v):
		return "", nil, errModified
	case domain.NormalizeText(string(cur)) == content:
		return domain.NoChangesText(f.t.DisplayPath), nil, nil
	}
	data := domain.WithLineEndings(string(cur), content)
	warn, err := f.validateWrite(ctx, true, int64(len(cur)), cur, []byte(data))
	if err != nil {
		return "", nil, err
	}
	s, err := f.put(ctx, []byte(data), execenv.IfVersion(execenv.Version(w.Version)), false)
	if conflict(err) {
		return "", nil, errModified
	}
	if err != nil {
		return "", s, err
	}
	return withNotice("The file "+f.t.DisplayPath+" has been updated successfully."+domain.FileStateCurrent, warn), s, nil
}
