package domain

import (
	"errors"
	"fmt"
	"strings"
)

// EditRequest replaces Old with New in the file at Path; Path decides only
// whether trailing whitespace in New is kept (markdown) or stripped.
type EditRequest struct {
	Path string
	Old  string
	New  string
	All  bool
}

// EditError is an edit that was not executed. Kind is ErrEditNoMatch or
// ErrEditAmbiguous; Matches counts the matches of an ambiguous Old.
// Notice, when set, says the file changed outside the model and goes
// before the quoted string (910e189 edit_file.go:146-154).
type EditError struct {
	Kind    error
	Matches int
	Old     string
	Notice  string
}

func (e *EditError) Error() string {
	if e.Kind == ErrEditAmbiguous {
		return fmt.Sprintf("Not executed: Found %d matches of the string to replace, but replace_all is false. "+
			"To replace all occurrences, set replace_all to true. To replace only one occurrence, please provide more "+
			"context to uniquely identify the instance.%s\nString: %s", e.Matches, noticeLine(e.Notice), e.Old)
	}
	note := ""
	if unicodeEscape.MatchString(e.Old) || hasNonASCII(e.Old) {
		note = ` (note: Edit also tried swapping \uXXXX escapes and their characters; neither form matched, so the ` +
			`mismatch is likely elsewhere in old_string. Re-read the file and copy the exact surrounding text.)`
	}
	return fmt.Sprintf("Not executed: String to replace not found in file.%s\nString: %s%s", noticeLine(e.Notice), e.Old, note)
}

func noticeLine(notice string) string {
	if notice == "" {
		return ""
	}
	return "\n" + notice
}

func (e *EditError) Unwrap() error { return e.Kind }

// Replace applies an edit to content. Old is matched exactly; then with
// curly quotes read as straight ones; then with its \uXXXX escapes as
// characters; then with its characters as the file's \uXXXX escapes. New
// is written in the style of the matched text. Matching, replacing and
// counting all run on the original text, so adjacent matches are all
// found. CRLF files stay CRLF. An edit that changes nothing returns
// content as it is, which the caller reports with NoChangesText.
func Replace(content string, req EditRequest) (string, error) {
	if req.Old == req.New {
		return "", ErrEditNoop
	}
	if req.Old == "" {
		return "", &EditError{Kind: ErrEditNoMatch}
	}
	text := strings.ReplaceAll(strings.ReplaceAll(content, "\r\n", "\n"), "\r", "\n")
	old, new := normalizeInput(req.Path, text, req.Old, req.New)
	actual := findActual(text, old)
	if actual == "" {
		return "", &EditError{Kind: ErrEditNoMatch, Old: old}
	}
	if n := strings.Count(text, actual); n > 1 && !req.All {
		return "", &EditError{Kind: ErrEditAmbiguous, Matches: n, Old: old}
	}
	new = keepEscapeStyle(old, actual, keepQuoteStyle(old, actual, new))
	out := replaceText(text, actual, new, req.All)
	if out == text {
		return content, nil
	}
	return WithLineEndings(content, out), nil
}

// ApplyEdit is Replace for callers that need only the content and the
// error kind.
func ApplyEdit(content, old, new string, all bool) (string, error) {
	out, err := Replace(content, EditRequest{Old: old, New: new, All: all})
	var ee *EditError
	if errors.As(err, &ee) {
		return "", ee.Kind
	}
	return out, err
}

func findActual(content, search string) string {
	if strings.Contains(content, search) {
		return search
	}
	if m := findQuoted(content, search); m != "" {
		return m
	}
	if unicodeEscape.MatchString(search) {
		if d := unescape(search); d != search && strings.Contains(content, d) {
			return d
		}
	}
	if hasNonASCII(search) && escapedLen(search) <= len(content) && strings.Contains(content, `\u`) {
		return findEscaped(content, search)
	}
	return ""
}
