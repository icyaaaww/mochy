package domain

import (
	"fmt"
	"strconv"
	"strings"
)

// GrepTruncatedNote follows output cut at the search's size limit.
const GrepTruncatedNote = "\n\n(Search output was truncated at the size limit; results are incomplete. Use a more specific pattern, path or glob.)"

// GrepText renders a search's output for the model in the requested mode,
// paged by offset and head_limit (5c7889d grep.go:112-470). A "./" that a
// search of "." prints is dropped, and a grep count of 0 left out.
func GrepText(a GrepArgs, out string, cut bool) string {
	var rows []string
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimPrefix(strings.TrimRight(l, "\r"), "./")
		if strings.TrimSpace(l) == "" || a.mode() == GrepCount && strings.HasSuffix(l, ":0") {
			continue
		}
		rows = append(rows, l)
	}
	limit := grepHeadLimit
	if a.HeadLimit != nil {
		limit = *a.HeadLimit
	}
	offset := max(intOf(a.Offset), 0)
	rows, applied := headLimit(rows, limit, offset)
	info := pageInfo(applied, offset)
	var b strings.Builder
	switch a.mode() {
	case GrepContent:
		b.WriteString(orText(strings.Join(rows, "\n"), "No matches found."))
		if info != "" {
			fmt.Fprintf(&b, "\n\n[Showing results with pagination = %s]", info)
		}
	case GrepCount:
		writeCount(&b, rows, info)
	default:
		writeFiles(&b, rows, info)
	}
	if cut {
		b.WriteString(GrepTruncatedNote)
	}
	return b.String()
}

func writeCount(b *strings.Builder, rows []string, info string) {
	total, files := 0, 0
	for _, r := range rows {
		i := strings.LastIndexByte(r, ':')
		if i < 0 {
			continue
		}
		if n, err := strconv.Atoi(strings.TrimSpace(r[i+1:])); err == nil {
			total += n
		}
		files++
	}
	b.WriteString(orText(strings.Join(rows, "\n"), "No matches found."))
	fmt.Fprintf(b, "\n\nFound %d total %s across %d %s.", total, plural(total, "occurrence"), files, plural(files, "file"))
	if info != "" {
		fmt.Fprintf(b, " with pagination = %s", info)
	}
}

func writeFiles(b *strings.Builder, rows []string, info string) {
	if len(rows) == 0 {
		b.WriteString("No files found")
		return
	}
	fmt.Fprintf(b, "Found %d %s", len(rows), plural(len(rows), "file"))
	if info != "" {
		b.WriteString(" " + info)
	}
	b.WriteString("\n" + strings.Join(rows, "\n"))
}

// headLimit skips offset rows and keeps limit of the rest, 0 for all;
// applied is the limit when it cut something.
func headLimit(rows []string, limit, offset int) (kept []string, applied int) {
	if offset >= len(rows) {
		return nil, 0
	}
	rows = rows[offset:]
	if limit > 0 && len(rows) > limit {
		return rows[:limit], limit
	}
	return rows, 0
}

func pageInfo(limit, offset int) string {
	var parts []string
	if limit != 0 {
		parts = append(parts, fmt.Sprintf("limit: %d", limit))
	}
	if offset != 0 {
		parts = append(parts, fmt.Sprintf("offset: %d", offset))
	}
	return strings.Join(parts, ", ")
}

func orText(s, empty string) string {
	if s == "" {
		return empty
	}
	return s
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}
