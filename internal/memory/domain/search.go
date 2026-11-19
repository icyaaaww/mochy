package domain

import (
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type MatchMode struct {
	Type      string `json:"type"`
	LineCount int    `json:"line_count,omitempty"`
}
type SearchRequest struct {
	Queries       []string   `json:"queries"`
	MatchMode     *MatchMode `json:"match_mode"`
	Path          *string    `json:"path"`
	Cursor        *string    `json:"cursor"`
	ContextLines  int        `json:"context_lines"`
	CaseSensitive *bool      `json:"case_sensitive"`
	Normalized    bool       `json:"normalized"`
	MaxResults    *int       `json:"max_results"`
}
type SearchMatch struct {
	Path           string   `json:"path"`
	MatchLine      int      `json:"match_line_number"`
	StartLine      int      `json:"content_start_line_number"`
	Content        string   `json:"content"`
	MatchedQueries []string `json:"matched_queries"`
}
type SearchResponse struct {
	Queries    []string      `json:"queries"`
	MatchMode  MatchMode     `json:"match_mode"`
	Path       *string       `json:"path"`
	Matches    []SearchMatch `json:"matches"`
	NextCursor *string       `json:"next_cursor"`
	Truncated  bool          `json:"truncated"`
}

// Search finds substring matches in the root's UTF-8 files, 200 a page.
func (b Backend) Search(ctx context.Context, r SearchRequest) (SearchResponse, error) {
	mode := MatchMode{Type: "any"}
	if r.MatchMode != nil {
		mode = *r.MatchMode
	}
	switch mode.Type {
	case "any", "all_on_same_line":
	case "all_within_lines":
		if mode.LineCount < 1 {
			return SearchResponse{}, invalidInput("all_within_lines.line_count must be a positive integer")
		}
	default:
		return SearchResponse{}, invalidInput("invalid match_mode")
	}
	if r.ContextLines < 0 {
		return SearchResponse{}, invalidInput("context_lines must not be negative")
	}
	prepare := func(s string) string {
		if r.CaseSensitive != nil && !*r.CaseSensitive {
			s = strings.ToLower(s)
		}
		if r.Normalized {
			s = strings.Map(func(c rune) rune {
				if unicode.IsLetter(c) || unicode.IsNumber(c) {
					return c
				}
				return -1
			}, s)
		}
		return s
	}
	if len(r.Queries) == 0 {
		return SearchResponse{}, invalidInput("queries must not be empty or contain empty strings")
	}
	queries := make([]string, len(r.Queries))
	prepared := make([]string, len(queries))
	for i, q := range r.Queries {
		queries[i] = strings.TrimSpace(q)
		prepared[i] = prepare(queries[i])
		if prepared[i] == "" {
			return SearchResponse{}, invalidInput("queries must not be empty or contain empty strings")
		}
	}
	matches := []SearchMatch{}
	pending := []string{optional(r.Path)}
	for len(pending) > 0 {
		current := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		entries, err := b.Files.List(ctx, current)
		if err != nil {
			return SearchResponse{}, err
		}
		for _, e := range entries {
			if e.Type == "directory" {
				pending = append(pending, e.Path)
				continue
			}
			raw, err := b.Files.Read(ctx, e.Path)
			if err != nil {
				return SearchResponse{}, err
			}
			if !utf8.Valid(raw) {
				continue
			}
			text := strings.TrimSuffix(string(raw), "\n")
			if len(raw) == 0 {
				continue
			}
			lines := strings.Split(text, "\n")
			flags := make([][]bool, len(lines))
			for i, line := range lines {
				lines[i] = strings.TrimSuffix(line, "\r")
				line = prepare(lines[i])
				flags[i] = make([]bool, len(queries))
				for j, q := range prepared {
					flags[i][j] = strings.Contains(line, q)
				}
			}
			type window struct {
				start, end int
				flags      []bool
			}
			var windows []window
			for start, found := range flags {
				if !slices.Contains(found, true) {
					continue
				}
				if mode.Type != "all_within_lines" {
					if mode.Type == "any" || !slices.Contains(found, false) {
						windows = append(windows, window{start, start, found})
					}
					continue
				}
				combined := make([]bool, len(queries))
				endLimit := start + min(mode.LineCount, len(lines)-start)
				for end := start; end < endLimit; end++ {
					for j, v := range flags[end] {
						combined[j] = combined[j] || v
					}
					if !slices.Contains(combined, false) {
						windows = append(windows, window{start, end, combined})
						break
					}
				}
			}
			for i, w := range windows {
				contained := false
				if mode.Type == "all_within_lines" {
					for j, other := range windows {
						if i != j && w.start <= other.start && w.end >= other.end && (w.start != other.start || w.end != other.end) {
							contained = true
							break
						}
					}
				}
				if contained {
					continue
				}
				lo := w.start - min(r.ContextLines, w.start)
				hi := w.end + 1 + min(r.ContextLines, len(lines)-w.end-1)
				found := []string{}
				for j, v := range w.flags {
					if v {
						found = append(found, queries[j])
					}
				}
				matches = append(matches, SearchMatch{e.Path, w.start + 1, lo + 1, strings.Join(lines[lo:hi], "\n"), found})
			}
		}
	}
	slices.SortFunc(matches, func(a, b SearchMatch) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return a.MatchLine - b.MatchLine
	})
	start, end, next, err := page(r.Cursor, r.MaxResults, 200, len(matches))
	if err != nil {
		return SearchResponse{}, err
	}
	return SearchResponse{queries, mode, r.Path, matches[start:end], next, next != nil}, nil
}
