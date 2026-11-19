package domain

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Files is a memory root; every path is relative to it. Read and List
// report a missing path as fs.ErrNotExist; Create is atomic and fails with
// fs.ErrExist when the path exists.
type Files interface {
	Read(ctx context.Context, p string) ([]byte, error)
	List(ctx context.Context, p string) ([]Entry, error)
	Create(ctx context.Context, p string, data []byte) error
}

// Entry is one listed file or directory.
type Entry struct {
	Path string `json:"path"`
	Type string `json:"entry_type"`
}

func invalidInput(format string, args ...any) error {
	return InputError{fmt.Errorf(format, args...)}
}

// ScopedPath is p cleaned within the root: an absolute path or one with a
// ".." segment is an InputError; one with a segment starting with "." is
// hidden, fs.ErrNotExist.
func ScopedPath(p string) (string, error) {
	if strings.HasPrefix(p, "/") || strings.ContainsRune(p, 0) {
		return "", invalidInput("path %q must stay within the memories root", p)
	}
	for part := range strings.SplitSeq(p, "/") {
		if part == ".." {
			return "", invalidInput("path %q must stay within the memories root", p)
		}
		if part != "." && strings.HasPrefix(part, ".") {
			return "", fmt.Errorf("path %q: %w", p, fs.ErrNotExist)
		}
	}
	p = path.Clean(p)
	if p == "." {
		p = ""
	}
	return p, nil
}

// The tool requests and responses, upstream's field names.
type (
	ListRequest struct {
		Path       *string `json:"path"`
		Cursor     *string `json:"cursor"`
		MaxResults *int    `json:"max_results"`
	}
	ListResponse struct {
		Path       *string `json:"path"`
		Entries    []Entry `json:"entries"`
		NextCursor *string `json:"next_cursor"`
		Truncated  bool    `json:"truncated"`
	}
	ReadRequest struct {
		Path       string `json:"path"`
		LineOffset *int   `json:"line_offset"`
		MaxLines   *int   `json:"max_lines"`
	}
	ReadResponse struct {
		Path      string `json:"path"`
		StartLine int    `json:"start_line_number"`
		Content   string `json:"content"`
		Truncated bool   `json:"truncated"`
	}
	NoteRequest struct {
		Filename string `json:"filename"`
		Note     string `json:"note"`
	}
)

// Backend is the memory tools' behavior over one root.
type Backend struct{ Files Files }

func optional(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func page(cursor *string, limit *int, maxSize, n int) (int, int, *string, error) {
	start := 0
	if cursor != nil {
		var err error
		start, err = strconv.Atoi(*cursor)
		if err != nil || start < 0 {
			return 0, 0, nil, invalidInput("cursor must be a non-negative integer")
		}
	}
	if start > n {
		return 0, 0, nil, invalidInput("cursor exceeds result count")
	}
	size := maxSize
	if limit != nil {
		if *limit < 1 {
			return 0, 0, nil, invalidInput("max_results must be positive")
		}
		size = min(*limit, maxSize)
	}
	end := start + min(size, n-start)
	var next *string
	if end < n {
		s := strconv.Itoa(end)
		next = &s
	}
	return start, end, next, nil
}

// List lists a directory's immediate entries, 2,000 a page.
func (b Backend) List(ctx context.Context, r ListRequest) (ListResponse, error) {
	entries, err := b.Files.List(ctx, optional(r.Path))
	if err != nil {
		return ListResponse{}, err
	}
	start, end, next, err := page(r.Cursor, r.MaxResults, 2000, len(entries))
	if err != nil {
		return ListResponse{}, err
	}
	return ListResponse{r.Path, entries[start:end], next, next != nil}, nil
}

// Read reads a UTF-8 file from a 1-indexed line, at most 20,000 tokens.
func (b Backend) Read(ctx context.Context, r ReadRequest) (ReadResponse, error) {
	offset := 1
	if r.LineOffset != nil {
		offset = *r.LineOffset
	}
	if offset < 1 {
		return ReadResponse{}, invalidInput("line_offset must be a 1-indexed line number")
	}
	if r.MaxLines != nil && *r.MaxLines < 1 {
		return ReadResponse{}, invalidInput("max_lines must be a positive integer")
	}
	raw, err := b.Files.Read(ctx, r.Path)
	if err != nil {
		return ReadResponse{}, err
	}
	if !utf8.Valid(raw) {
		return ReadResponse{}, errors.New("file is not UTF-8")
	}
	text := string(raw)
	start := 0
	for line := 1; line < offset; line++ {
		i := strings.IndexByte(text[start:], '\n')
		if i < 0 {
			return ReadResponse{}, invalidInput("line_offset exceeds file length")
		}
		start += i + 1
	}
	end := len(text)
	if r.MaxLines != nil {
		pos := start
		for range *r.MaxLines {
			i := strings.IndexByte(text[pos:], '\n')
			if i < 0 {
				pos = len(text)
				break
			}
			pos += i + 1
		}
		end = pos
	}
	content := TruncateTokens(text[start:end], 20000)
	return ReadResponse{r.Path, offset, content, end < len(text) || content != text[start:end]}, nil
}

var noteName = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}-[0-9]{2}-[0-9]{2}-[a-z0-9-]{1,80}[.]md$`)

// AddNote creates one append-only ad-hoc note; an existing name fails.
func (b Backend) AddNote(ctx context.Context, r NoteRequest) error {
	if len(r.Filename) > 128 || !noteName.MatchString(r.Filename) {
		return invalidInput("filename must use YYYY-MM-DDTHH-MM-SS-<slug>.md with 1-80 lowercase ASCII letters, digits, or hyphens")
	}
	if strings.TrimSpace(r.Note) == "" {
		return invalidInput("ad-hoc note must not be empty")
	}
	return b.Files.Create(ctx, NotesDir+"/"+r.Filename, []byte(r.Note))
}
