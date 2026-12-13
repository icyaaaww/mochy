package domain

import (
	"errors"
	"path"
	"strings"

	"github.com/mochyai/mochy/internal/tool"
)

// Witness errors become error results for the model; their text is the
// model's guidance.
var (
	//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
	ErrNotRead = errors.New("Not executed: file has not been read yet. Read it first before writing to it. " +
		"If you are sure you read it earlier, the record may have been cleared, for example by context compaction; just Read it again.")
	//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
	ErrTruncatedRead = errors.New("Not executed: the last Read of this file was cut short, so it does not count. " +
		"Read it with offset and limit first.")
	// ErrModifiedSinceRead is followed by ChangesNotShown.
	//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
	ErrModifiedSinceRead = errors.New("Not executed: File has been modified since read, either by the user or by a linter. " +
		"Read it again before attempting to write it.")
	ErrNotConfirmed = errors.New("not confirmed")
)

// NotConfirmedError is a write whose result is unknown: it may or may not
// have landed. The caller also records an Invalid state for the path.
type NotConfirmedError struct {
	Create bool
	Delete bool
	Path   string
	Err    error
}

func (e *NotConfirmedError) Error() string {
	op := "Write"
	switch {
	case e.Delete:
		op = "Delete"
	case e.Create:
		op = "Create"
	}
	s := op + " not confirmed for " + e.Path + "; use Read to verify before retrying"
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

func (e *NotConfirmedError) Unwrap() []error { return []error{ErrNotConfirmed, e.Err} }

// FileChangedNote is the note for a file changed outside the model since
// it last read or wrote it.
const FileChangedNote = "Note: this file changed on disk since you last read or wrote it. That's usually deliberate, " +
	"so take it as the current state rather than reverting it; if the change looks wrong, say so rather than undoing it " +
	"yourself \u2014 otherwise no need to call it out."

// FileStateCurrent follows a successful tracked write.
const FileStateCurrent = " (file state is current in your context \u2014 no need to Read it back)"

// RepeatReadText answers a Read that repeats the last one on an unchanged
// file.
const RepeatReadText = "Wasted call \u2014 file unchanged since your last Read. Refer to that earlier tool_result instead."

// NoChangesText reports a write that would not change the file.
func NoChangesText(p string) string {
	return "No changes: " + p + " already has the requested content."
}

// ChangesNotShown follows a refusal of a file that changed after the
// model's baseline.
const ChangesNotShown = "The changes are not shown here; use Read if you need the current content."

// CleanPath normalises a world path: a drive path gets an upper-case
// letter and forward slashes, as a machine reports its own.
func CleanPath(p string) string {
	if !isDrivePath(p) {
		return path.Clean(p)
	}
	p = path.Clean(strings.ToUpper(p[:1]) + strings.ReplaceAll(p[1:], `\`, "/"))
	if len(p) == 2 {
		p += "/"
	}
	return p
}

func isDrivePath(p string) bool {
	return len(p) >= 2 && p[1] == ':' && (len(p) == 2 || p[2] == '/' || p[2] == '\\') &&
		(p[0] >= 'a' && p[0] <= 'z' || p[0] >= 'A' && p[0] <= 'Z')
}

// Witness returns the newest state the model can see for path in world,
// the baseline an Edit or Write of an existing file needs. Notices never
// authorize. The newest state decides: an Invalid one voids older reads
// and a Truncated one does not count.
func Witness(files *tool.FileContext, world, p string) (tool.FileState, error) {
	if files == nil {
		return tool.FileState{}, ErrNotRead
	}
	p = CleanPath(p)
	for i := len(files.States) - 1; i >= 0; i-- {
		s := files.States[i]
		if s.World != world || CleanPath(s.Path) != p {
			continue
		}
		switch {
		case s.Invalid:
			return tool.FileState{}, ErrNotRead
		case s.Truncated:
			return tool.FileState{}, ErrTruncatedRead
		}
		return s, nil
	}
	return tool.FileState{}, ErrNotRead
}

// RepeatRead reports whether a Read of offset and limit at version repeats
// the read that produced s.
func RepeatRead(s tool.FileState, offset, limit int, version string) bool {
	return !s.Invalid && !s.Truncated && s.ReadOffset == offset && s.ReadLimit == limit && s.Version == version
}
