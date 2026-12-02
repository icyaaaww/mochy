package app

import (
	"context"
	"fmt"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/resourceuri"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// readDesc is 0fe2cfe result_readers.go:14-19, form-neutral without cloud
// space specifics (which are injected via environment context when enabled).
const readDesc = `Read a file from the active environment. Returns content using cat -n format, with line numbers starting at 1.
- The file_path must be an absolute path inside the environment.
- Accepts attachment:/<node_id>/<n> handles from conversation history to inspect attached images.
- Reads the whole file by default, cut short at 120KB with a next-page hint. With limit, or offset past line 1, a range over 120KB is an error. Without limit, a file over 256KB is an error.
- Use offset and limit to paginate through large files.
- Reads images (PNG, JPG, GIF, WebP) and presents them visually; offset and limit do not apply to images.
- Cannot read other binary files or directories.`

// readFile is Read. It bounds its own result, so it is never saved to a
// file: reading a saved result cannot save it again. An attachment:/
// reference is readable in every run Read is in; an environment path and a
// space:/ reference need the file tools, except the saved result of a web
// call (readsWorld).
func readFile(images ImageStore, space CloudSpace, conv ConversationImages) toolrt.Tool {
	traits := pure(GroupFS, tool.Yes, tool.Needs{})
	traits.NoSpill = true
	return fileTool{
		info: info(ToolReadFile, readDesc, map[string]*schema.ParameterInfo{
			"file_path": str("File path inside the environment or an attachment:/<node_id>/<n> reference from conversation history"),
			"offset":    integer("The line number to start reading from. Only provide if the file is too large to read at once."),
			"limit":     integer("The number of lines to read. Only provide if the file is too large to read at once."),
		}, "file_path"),
		traits: traits,
		run: func(ctx context.Context, sc toolrt.Scope, args string) (fileOutput, *tool.FileState, error) {
			var a domain.ReadArgs
			if err := decode(args, &a); err != nil {
				return fileOutput{}, nil, err
			}
			offset, limit, err := a.Range()
			if err != nil {
				return fileOutput{}, nil, err
			}
			ref, err := resourceuri.Parse(a.FilePath)
			switch {
			case err != nil:
				return fileOutput{}, nil, err
			case ref.Kind == resourceuri.KindAttachment:
				out, err := readAttachment(ctx, images, conv, sc, a.FilePath, ref.Attachment)
				return out, nil, err
			case ref.Kind == resourceuri.KindSpace:
				if !domain.HasGroup(sc.Selection, GroupFS) {
					return fileOutput{}, nil, errNoFileTools
				}
				return readCloudSpace(ctx, images, space, sc, a.FilePath, ref, offset, limit)
			case !readsWorld(sc, ref.Path):
				return fileOutput{}, nil, errNoFileTools
			}
			return readWorldFile(ctx, images, sc, ref.Path, offset, limit)
		},
	}
}

// errNoFileTools refuses an environment path or a space:/ reference in a
// run without the file tools.
var errNoFileTools = fmt.Errorf("this run does not have the file tools (the %s tool group): Read takes only attachment:/<node_id>/<n> references here", GroupFS)

// readsWorld reports whether Read may open path in the environment: with
// the file tools, or for a web run the very file a web result the model
// sees was saved to.
func readsWorld(sc toolrt.Scope, path string) bool {
	if domain.HasGroup(sc.Selection, GroupFS) {
		return true
	}
	by := sc.Files.SavedBy(path)
	return domain.HasGroup(sc.Selection, GroupWeb) && (by == ToolWebSearch || by == ToolWebFetch)
}

// readable checks raw content against the Read rules and returns it as
// normalized text.
func readable(display string, b []byte, limit int) (string, error) {
	switch {
	case len(b) > domain.MaxFileBytes:
		return "", domain.FileTooLargeError(int64(len(b)))
	case domain.IsBinary(b):
		return "", domain.ReadBinaryError(display)
	case limit == 0 && len(b) > domain.MaxReadBytes:
		return "", domain.ReadTooLargeError(len(b))
	}
	return domain.NormalizeText(string(b)), nil
}

// readWorldFile reads a World file and records what the model saw. A
// repeat of the visible Read of an unchanged file points back to it. An
// image is read whole, whatever offset and limit say.
func readWorldFile(ctx context.Context, images ImageStore, sc toolrt.Scope, path string, offset, limit int) (
	fileOutput, *tool.FileState, error) {
	f, unlock, err := openWorldFile(ctx, sc, path, toolrt.PathRead)
	if err != nil {
		return fileOutput{}, nil, err
	}
	defer unlock()
	info, exists, err := f.stat(ctx)
	switch {
	case err != nil:
		return fileOutput{}, nil, err
	case !exists:
		return fileOutput{}, nil, f.notExist(ctx)
	case info.IsDir:
		return fileOutput{}, nil, domain.ReadDirError(f.t.DisplayPath)
	case info.Size > domain.MaxFileBytes:
		return fileOutput{}, nil, domain.FileTooLargeError(info.Size)
	}
	b, v, exists, err := f.readRaw(ctx)
	switch {
	case err != nil:
		return fileOutput{}, nil, err
	case !exists:
		return fileOutput{}, nil, f.notExist(ctx)
	}
	if isImagePath(path, b) {
		return readWorldImage(ctx, images, sc, f, b, v)
	}
	text, err := readable(f.t.DisplayPath, b, limit)
	if err != nil {
		return fileOutput{}, nil, err
	}
	f.saw(v, text)
	if w, err := f.witness(sc); err == nil && domain.RepeatRead(w, offset, limit, string(v)) {
		return fileOutput{text: domain.RepeatReadText}, nil, nil
	}
	p, err := domain.RenderPage(f.t.DisplayPath, text, offset, limit)
	if err != nil || p.PastEnd {
		return fileOutput{text: p.Text}, nil, err
	}
	s := f.state(v)
	s.ReadOffset, s.ReadLimit, s.Truncated = offset, limit, p.Cut
	return fileOutput{text: p.Text}, s, nil
}
