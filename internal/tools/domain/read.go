package domain

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/mochyai/mochy/internal/resourceuri"
)

// ToolRead is the file-reading tool's name.
const ToolRead = "Read"

// ToolShell is the shell tool's name, which file tool texts point to.
const ToolShell = ToolExecCommand

// Read limits.
const (
	MaxReadContent = 120 << 10    // the most text one Read returns
	MaxFileBytes   = PersistLimit // scan cap for text Read, and max size for Edit and image Read
)

// Argument errors of the file tools (5c7889d read_file.go:89-100).
var (
	ErrNoFilePath     = errors.New("file_path is required")
	ErrNegativeOffset = errors.New("offset must not be negative")
	ErrLimitTooSmall  = errors.New("limit must be at least 1")
)

// ReadArgs are the arguments of Read.
type ReadArgs struct {
	FilePath string `json:"file_path"`
	Offset   *int   `json:"offset"`
	Limit    *int   `json:"limit"`
}

// Range returns the 1-based first line and the limit, 0 for none. Offset 0
// is line 1.
func (a ReadArgs) Range() (offset, limit int, err error) {
	switch {
	case a.FilePath == "":
		return 0, 0, ErrNoFilePath
	case a.Offset != nil && *a.Offset < 0:
		return 0, 0, ErrNegativeOffset
	case a.Limit != nil && *a.Limit < 1:
		return 0, 0, ErrLimitTooSmall
	}
	offset = 1
	if a.Offset != nil && *a.Offset > 0 {
		offset = *a.Offset
	}
	if a.Limit != nil {
		limit = *a.Limit
	}
	return offset, limit, nil
}

// NormalizeText strips a UTF-8 BOM and turns CRLF and CR into LF.
func NormalizeText(s string) string {
	s = strings.TrimPrefix(s, "\xEF\xBB\xBF")
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// IsUTF16 reports a UTF-16LE byte order mark.
func IsUTF16(b []byte) bool { return len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE }

// IsBinary reports a NUL byte in the first 512 bytes.
func IsBinary(b []byte) bool {
	return bytes.IndexByte(b[:min(512, len(b))], 0) >= 0
}

// FormatBytes renders a size as the old texts do: 1.5MB, 2.0KB, 12B.
func FormatBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1fMB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1fKB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%dB", n)
}

// The errors below are model-facing guidance, worded as the old tools did.

// ReadBinaryError is a Read of a binary or UTF-16 file.
func ReadBinaryError(p string) error {
	kind := "binary"
	if ext := path.Ext(p); ext != "" {
		kind += " " + ext
	}
	//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
	return fmt.Errorf("This tool cannot read binary files. The file appears to be a %s file. Use a skill for this file "+
		"type if one is available, or a shell command or script that can read the format.", kind)
}

// FileTooLargeError is an image over MaxFileBytes. When size is unknown
// (<= MaxFileBytes), the actual size is omitted rather than fabricating one.
func FileTooLargeError(size int64) error {
	if size <= MaxFileBytes {
		//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
		return fmt.Errorf("Image file exceeds maximum allowed size (%s). Resize or compress the image before reading it.",
			FormatBytes(MaxFileBytes))
	}
	//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
	return fmt.Errorf("Image file (%s) exceeds maximum allowed size (%s). Resize or compress the image before reading it.",
		FormatBytes(size), FormatBytes(MaxFileBytes))
}

// ScanLimitError is a Read that scanned scanned raw bytes from the start of the
// file without reaching or completing the requested lines.
func ScanLimitError(scanned int64, offset int) error {
	//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
	return fmt.Errorf("Scanned the first %s of the file without reaching or completing the requested lines (starting at line %d). "+
		"Use shell tools (e.g. head, sed, awk, or grep) to inspect content further into large files.",
		FormatBytes(scanned), offset)
}

// ReadDirError is a Read of a directory.
func ReadDirError(p string) error {
	return fmt.Errorf("%s is a directory, not a file. Use %s with ls to list directory contents", p, ToolShell)
}

// SpaceDirError is a Read of a directory of the space: ref as the model
// wrote it, dir its space path ("" for the root).
func SpaceDirError(ref, dir string) error {
	pat := resourceuri.FormatSpace("") + "**"
	if dir != "" {
		pat = resourceuri.FormatSpace(dir) + "/**"
	}
	return fmt.Errorf("%s is a directory, not a file. Use %s with pattern %q to list its files", ref, ToolGlob, pat)
}

// DirError is an Edit or Write of a directory.
func DirError(p string) error { return fmt.Errorf("%s is a directory, not a file", p) }

// FileNotExistError is the missing-file error with the working directory
// and, when there is one, a similarly named file.
func FileNotExistError(cwd, suggestion string) error {
	msg := "File does not exist. Note: your current working directory is " + cwd + "."
	if suggestion != "" {
		msg += " Did you mean " + suggestion + "?"
	}
	return errors.New(msg)
}

// SimilarName picks the entry of names most like base: the same name with
// another extension, then the same name in another case, then one that
// contains it (5c7889d edit_util.go:825-851).
func SimilarName(base string, names []string) string {
	stem := strings.TrimSuffix(base, path.Ext(base))
	best, bestScore := "", 0
	for _, n := range names {
		score := 0
		switch {
		case n == base:
			continue
		case strings.EqualFold(strings.TrimSuffix(n, path.Ext(n)), stem):
			score = 3
		case strings.EqualFold(n, base):
			score = 2
		case strings.Contains(strings.ToLower(n), strings.ToLower(stem)):
			score = 1
		}
		if score > bestScore {
			best, bestScore = n, score
		}
	}
	return best
}

// Edit refusals of the file's form (5c7889d edit_file.go:96-114).

// EditTooLargeError is an Edit of a file over MaxFileBytes.
func EditTooLargeError(size int64) error {
	//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
	return fmt.Errorf("File is too large to edit (%s). Maximum editable file size is %s.", FormatBytes(size), FormatBytes(MaxFileBytes))
}

// EditUTF16Error is an Edit of a UTF-16LE file.
func EditUTF16Error(p string) error {
	return fmt.Errorf("file appears to be UTF-16LE encoded: %s. Editing UTF-16 files is not supported", p)
}

// EditBinaryError is an Edit of a binary file.
func EditBinaryError(p string) error {
	return fmt.Errorf("binary file detected: %s. Use %s with sed to edit", p, ToolShell)
}

// ErrFileExists refuses an empty old_string for a file with content.
//
//lint:ignore ST1005 model-facing guidance text, worded as the model reads it
var ErrFileExists = errors.New("Cannot create new file - file already exists.")
