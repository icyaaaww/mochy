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

var errNotNativePath = errors.New("this tool takes a native path of the environment; a space:/ or attachment:/ reference is for Read only")

type writeArgs struct {
	FilePath string `json:"file_path"`
	Content  string `json:"content"`
}

// worldPath is path as a native path of the World: only Read takes a space
// or attachment reference.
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

// conflict reports a write the guard refused: the file changed, or went
// away, after the version the write was based on.
func conflict(err error) bool {
	return errors.Is(err, execenv.ErrVersionConflict) || errors.Is(err, fs.ErrNotExist)
}

// put writes data under g and records the text written. A write that may
// have landed but was not confirmed returns a NotConfirmedError with an
// Invalid state, which voids every earlier baseline of the file.
func (f worldFile) put(ctx context.Context, data []byte, g execenv.Guard, create bool) (*tool.FileState, error) {
	v, err := f.fs.Write(ctx, f.t, data, g)
	switch {
	case err == nil:
		f.saw(v, domain.NormalizeText(string(data)))
		return f.state(v), nil
	case conflict(err):
		return nil, err
	}
	s := f.state("")
	s.Invalid = true
	return s, &domain.NotConfirmedError{Create: create, Path: f.t.DisplayPath, Err: err}
}

// writeDesc is 5c7889d tools.go:172-179 verbatim.
const writeDesc = `Writes a file to the active environment.

Usage:
- This tool will overwrite the existing file if there is one at the provided path.
- For an existing file, a Read, Edit or Write of it must remain in the current context. A partial Read is sufficient. If the file changed on disk since then, Write fails; Read it again first.
- Prefer the Edit tool for modifying existing files — it only sends the diff. Only use this tool to create new files or for complete rewrites.
- NEVER create documentation files (*.md) or README files unless explicitly requested by the User.
- Only use emojis if the user explicitly requests it. Avoid writing emojis to files unless asked.`

func writeFile() toolrt.Tool {
	return fileTool{
		info: info(ToolWriteFile, writeDesc, map[string]*schema.ParameterInfo{
			"file_path": str("The absolute path to the file to write (must be absolute, not relative)"),
			"content":   str("The content to write to the file"),
		}, "file_path", "content"),
		traits: pure(GroupFS, tool.No, tool.Needs{World: true}),
		run: textOnly(func(ctx context.Context, sc toolrt.Scope, args string) (string, *tool.FileState, error) {
			var a writeArgs
			if err := decode(args, &a); err != nil {
				return "", nil, err
			}
			f, _, _, unlock, err := openWritable(ctx, sc, a.FilePath)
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
	p, err := worldPath(filePath)
	if err != nil {
		return worldFile{}, execenv.Info{}, false, nil, err
	}
	f, unlock, err := openWorldFile(ctx, sc, p)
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
		s, err := f.put(ctx, []byte(content), execenv.CreateIfAbsent(), true)
		if conflict(err) {
			return "", nil, errModified
		}
		return "File created successfully at: " + f.t.DisplayPath + domain.FileStateCurrent, s, err
	}
	w, err := f.writeBase(sc)
	switch {
	case err != nil:
		return "", nil, err
	case w.Version != string(v):
		return "", nil, errModified
	case domain.NormalizeText(string(cur)) == content:
		return domain.NoChangesText(f.t.DisplayPath), nil, nil
	}
	data := domain.WithLineEndings(string(cur), content)
	s, err := f.put(ctx, []byte(data), execenv.IfVersion(execenv.Version(w.Version)), false)
	f.wrote(w, s, err)
	if conflict(err) {
		return "", nil, errModified
	}
	return "The file " + f.t.DisplayPath + " has been updated successfully." + domain.FileStateCurrent, s, err
}
