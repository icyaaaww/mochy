package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"time"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/resourceuri"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// readDesc is form-neutral without cloud space specifics (which are injected
// via environment context when enabled).
const readDesc = `Read a file from the active environment. Returns content using cat -n format, with line numbers starting at 1.
- The file_path must be an absolute path inside the environment.
- Accepts attachment:/<node_id>/<n> handles from conversation history to inspect attached images.
- Streams from offset (default 1) up to limit lines (if given) and caps each response at 120KB, stopping cleanly on whole lines with a continuation offset when truncated. A single line over 120KB cannot be read directly; search for specific content instead.
- Scans at most the first 16MB of a file; use shell tools (e.g. head, sed, awk, or grep) to inspect content further into large files.
- Reads images (PNG, JPG, GIF, WebP) up to 16MB and presents them visually; offset and limit do not apply to images.
- Cannot read other binary files or directories.`

// readFile is Read. It bounds its own result, so it is never saved to a
// file: reading a saved result cannot save it again. An attachment:/
// reference is readable in every run Read is in; an environment path and a
// space:/ reference need the file tools, except the saved result of a web
// call (readsWorld).
func readFile(images ImageStore, space CloudSpace, conv ConversationImages, clock kernel.Clock) toolrt.Tool {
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
			var (
				out       fileOutput
				state     *tool.FileState
				finish    func(context.Context, time.Time)
				fileMtime time.Time
				delivered bool
			)
			switch {
			case err != nil:
				return fileOutput{}, nil, err
			case ref.Kind == resourceuri.KindAttachment:
				canPull := domain.AgentPullsAttachments(sc.Selection, space != nil)
				out, err := readAttachment(ctx, images, conv, sc, a.FilePath, ref.Attachment, canPull)
				return out, nil, err
			case ref.Kind == resourceuri.KindSpace:
				if !domain.HasGroup(sc.Selection, GroupFS) {
					return fileOutput{}, nil, errNoFileTools
				}
				out, state, finish, fileMtime, delivered, err = readCloudSpace(ctx, images, space, sc, a.FilePath, ref, offset, limit, clock)
			case !readsWorld(sc, ref.Path):
				return fileOutput{}, nil, errNoFileTools
			default:
				out, state, finish, fileMtime, delivered, err = readWorldFile(ctx, images, sc, ref.Path, offset, limit, clock)
			}
			if err == nil && delivered && finish != nil {
				finish(ctx, fileMtime)
			}
			return out, state, err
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

// readSource is an opened World or Cloud Space file handed to the unified
// streaming Read pipeline.
type readSource struct {
	world   string
	path    string
	display string
	version string
	size    int64
	body    io.ReadCloser
}

// readOpened executes the unified streaming Read pipeline shared by World and
// Cloud Space files: repeat-read deduplication, 512-byte binary/image sniff,
// image handling up to MaxFileBytes, optional diff-baseline caching up to
// DiffInputLimit, streaming line pagination, and FileState witness gating at
// MaxFileBytes.
func readOpened(ctx context.Context, images ImageStore, sc toolrt.Scope, src readSource, offset, limit int) (
	fileOutput, *tool.FileState, bool, error) {
	defer src.body.Close()
	if src.version != "" {
		if w, err := domain.Witness(sc.Files, src.world, src.path); err == nil && domain.RepeatRead(w, offset, limit, src.version) {
			return fileOutput{text: domain.RepeatReadText}, nil, false, nil
		}
	}
	if src.size > domain.MaxFileBytes && isImagePath(src.path, nil) {
		return fileOutput{}, nil, false, domain.FileTooLargeError(src.size)
	}
	bufSize := 512
	if src.size <= domain.DiffInputLimit {
		bufSize = domain.DiffInputLimit + 1
	}
	br := bufio.NewReaderSize(src.body, bufSize)
	head, peekErr := br.Peek(512)
	if peekErr != nil && !errors.Is(peekErr, io.EOF) {
		return fileOutput{}, nil, false, peekErr
	}
	if isImagePath(src.path, head) {
		if src.size > domain.MaxFileBytes {
			return fileOutput{}, nil, false, domain.FileTooLargeError(src.size)
		}
		raw, err := readBounded(br, domain.MaxFileBytes, domain.FileTooLargeError(0))
		if err != nil {
			return fileOutput{}, nil, false, err
		}
		out, err := fitAndStoreImage(ctx, images, sc.Owner, src.display, raw)
		if err != nil {
			return fileOutput{}, nil, false, err
		}
		return out, &tool.FileState{World: src.world, Path: src.path, Version: src.version}, false, nil
	}
	if domain.IsBinary(head) {
		return fileOutput{}, nil, false, domain.ReadBinaryError(src.display)
	}
	var full []byte
	haveFull := false
	if errors.Is(peekErr, io.EOF) {
		full, haveFull = head, true
	} else if src.size <= domain.DiffInputLimit {
		p, err := br.Peek(domain.DiffInputLimit + 1)
		if err != nil && !errors.Is(err, io.EOF) {
			return fileOutput{}, nil, false, err
		}
		if errors.Is(err, io.EOF) {
			full, haveFull = p, true
		}
	}
	if haveFull {
		recordSeen(src.world, src.path, src.version, domain.NormalizeText(string(full)))
	}
	pg, err := domain.ReadPage(br, src.display, offset, limit)
	if err != nil || pg.PastEnd {
		return fileOutput{text: pg.Text}, nil, false, err
	}
	delivered := pg.Text != domain.ReadEmptyText
	if !haveFull && (src.size <= 0 || src.size > domain.MaxFileBytes) {
		return fileOutput{text: pg.Text}, nil, delivered, nil
	}
	return fileOutput{text: pg.Text}, &tool.FileState{
		World:      src.world,
		Path:       src.path,
		Version:    src.version,
		ReadOffset: offset,
		ReadLimit:  limit,
		Truncated:  pg.Cut,
	}, delivered, nil
}

// readWorldFile opens a World file and streams it through readOpened. Repeat
// reads and oversized image paths return from Stat without opening a reader.
func readWorldFile(ctx context.Context, images ImageStore, sc toolrt.Scope, path string, offset, limit int, clock kernel.Clock) (
	fileOutput, *tool.FileState, func(context.Context, time.Time), time.Time, bool, error) {
	f, finish, unlock, err := openWorldFileWithRead(ctx, sc, path, toolrt.PathRead, clock)
	if err != nil {
		return fileOutput{}, nil, nil, time.Time{}, false, err
	}
	defer unlock()
	info, exists, err := f.stat(ctx)
	switch {
	case err != nil:
		return fileOutput{}, nil, nil, time.Time{}, false, err
	case !exists:
		return fileOutput{}, nil, nil, time.Time{}, false, f.notExist(ctx)
	case info.IsDir:
		return fileOutput{}, nil, nil, time.Time{}, false, domain.ReadDirError(f.t.DisplayPath)
	}
	if info.Version != "" {
		if w, err := f.witness(sc); err == nil && domain.RepeatRead(w, offset, limit, string(info.Version)) {
			return fileOutput{text: domain.RepeatReadText}, nil, nil, time.Time{}, false, nil
		}
	}
	if info.Size > domain.MaxFileBytes && isImagePath(f.t.Path, nil) {
		return fileOutput{}, nil, nil, time.Time{}, false, domain.FileTooLargeError(info.Size)
	}
	r, v, err := execenv.NewReader(ctx, f.fs, f.t)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fileOutput{}, nil, nil, time.Time{}, false, f.notExist(ctx)
	case err != nil:
		return fileOutput{}, nil, nil, time.Time{}, false, err
	}
	size := info.Size
	if v != info.Version {
		size = 0
	}
	out, fs, delivered, err := readOpened(ctx, images, sc, readSource{
		world:   f.world,
		path:    domain.CleanPath(f.t.Path),
		display: f.t.DisplayPath,
		version: string(v),
		size:    size,
		body:    io.NopCloser(r),
	}, offset, limit)
	return out, fs, finish, info.ModTime, delivered, err
}
