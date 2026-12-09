package domain

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	diffContextLines = 3
	maxLCSCells      = 2_000_000
)

type diffOp uint8

const (
	diffEqual diffOp = iota
	diffDelete
	diffInsert
)

type diffLine struct {
	op   diffOp
	text string
}

// CanonicalText normalizes line endings and trailing newlines so summary
// cleanliness checks and UnifiedDiff share one canonical comparison rule.
func CanonicalText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.TrimRight(s, "\n")
}

// UnifiedDiff computes a standard unified diff between before and after for
// relPath. Every owner manual edit uses this single format regardless of size.
// Returns "" when canonical inputs produce no hunks.
func UnifiedDiff(relPath, before, after string) string {
	bNorm := CanonicalText(before)
	aNorm := CanonicalText(after)
	if bNorm == aNorm {
		return ""
	}
	bLines := splitDiffLines(bNorm)
	aLines := splitDiffLines(aNorm)

	edits := computeLineEdits(bLines, aLines)
	if len(edits) == 0 {
		return ""
	}

	var hunks strings.Builder
	if !writeUnifiedHunks(&hunks, edits) {
		return ""
	}
	var out strings.Builder
	fmt.Fprintf(&out, "--- a/%s\n+++ b/%s\n", relPath, relPath)
	out.WriteString(hunks.String())
	return strings.TrimSuffix(out.String(), "\n")
}

func splitDiffLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func computeLineEdits(a, b []string) []diffLine {
	// Strip common prefix and suffix to shrink DP work.
	prefix := 0
	for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
		prefix++
	}
	aEnd, bEnd := len(a), len(b)
	for aEnd > prefix && bEnd > prefix && a[aEnd-1] == b[bEnd-1] {
		aEnd--
		bEnd--
	}

	var edits []diffLine
	for i := 0; i < prefix; i++ {
		edits = append(edits, diffLine{op: diffEqual, text: a[i]})
	}

	midA := a[prefix:aEnd]
	midB := b[prefix:bEnd]
	switch {
	case len(midA) == 0:
		for _, l := range midB {
			edits = append(edits, diffLine{op: diffInsert, text: l})
		}
	case len(midB) == 0:
		for _, l := range midA {
			edits = append(edits, diffLine{op: diffDelete, text: l})
		}
	case len(midA)*len(midB) > maxLCSCells:
		for _, l := range midA {
			edits = append(edits, diffLine{op: diffDelete, text: l})
		}
		for _, l := range midB {
			edits = append(edits, diffLine{op: diffInsert, text: l})
		}
	default:
		edits = append(edits, lcsEdits(midA, midB)...)
	}

	for i := aEnd; i < len(a); i++ {
		edits = append(edits, diffLine{op: diffEqual, text: a[i]})
	}
	return edits
}

func lcsEdits(a, b []string) []diffLine {
	n, m := len(a), len(b)
	cols := m + 1
	dp := make([]int, (n+1)*cols)
	for i := n - 1; i >= 0; i-- {
		row := i * cols
		nextRow := (i + 1) * cols
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[row+j] = dp[nextRow+j+1] + 1
			} else if dp[nextRow+j] >= dp[row+j+1] {
				dp[row+j] = dp[nextRow+j]
			} else {
				dp[row+j] = dp[row+j+1]
			}
		}
	}
	var out []diffLine
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && a[i] == b[j]:
			out = append(out, diffLine{op: diffEqual, text: a[i]})
			i++
			j++
		case i < n && (j == m || dp[(i+1)*cols+j] >= dp[i*cols+j+1]):
			out = append(out, diffLine{op: diffDelete, text: a[i]})
			i++
		default:
			out = append(out, diffLine{op: diffInsert, text: b[j]})
			j++
		}
	}
	return out
}

func writeUnifiedHunks(out *strings.Builder, edits []diffLine) bool {
	type span struct{ start, end int }
	var hunks []span
	for i, e := range edits {
		if e.op == diffEqual {
			continue
		}
		s := max(0, i-diffContextLines)
		end := min(len(edits), i+diffContextLines+1)
		if len(hunks) > 0 && s <= hunks[len(hunks)-1].end {
			hunks[len(hunks)-1].end = end
		} else {
			hunks = append(hunks, span{start: s, end: end})
		}
	}
	if len(hunks) == 0 {
		return false
	}
	for _, h := range hunks {
		oldStart, newStart := 1, 1
		for i := 0; i < h.start; i++ {
			switch edits[i].op {
			case diffEqual:
				oldStart++
				newStart++
			case diffDelete:
				oldStart++
			case diffInsert:
				newStart++
			}
		}
		oldCount, newCount := 0, 0
		for i := h.start; i < h.end; i++ {
			switch edits[i].op {
			case diffEqual:
				oldCount++
				newCount++
			case diffDelete:
				oldCount++
			case diffInsert:
				newCount++
			}
		}
		if oldCount == 0 && oldStart > 0 {
			oldStart--
		}
		if newCount == 0 && newStart > 0 {
			newStart--
		}
		fmt.Fprintf(out, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for i := h.start; i < h.end; i++ {
			switch edits[i].op {
			case diffEqual:
				out.WriteByte(' ')
			case diffDelete:
				out.WriteByte('-')
			case diffInsert:
				out.WriteByte('+')
			}
			out.WriteString(edits[i].text)
			out.WriteByte('\n')
		}
	}
	return true
}

// SliceUTF8Page returns the next UTF-8 rune-aligned slice of s starting at byte
// offset within maxBytes. For multi-line diffs it prefers breaking right after
// a newline near the end of the page, while single lines exceeding maxBytes
// split cleanly on a UTF-8 rune boundary so every diff makes forward progress
// without loss or invalid UTF-8.
func SliceUTF8Page(s string, offset, maxBytes int) (chunk string, nextOffset int) {
	if offset < 0 {
		offset = 0
	}
	if offset >= len(s) {
		return "", len(s)
	}
	// Align start offset forward to a valid rune boundary if needed.
	for offset < len(s) && !utf8.RuneStart(s[offset]) {
		offset++
	}
	if offset >= len(s) {
		return "", len(s)
	}
	if maxBytes <= 0 || offset+maxBytes >= len(s) {
		return s[offset:], len(s)
	}
	end := offset + maxBytes
	for end > offset && !utf8.RuneStart(s[end]) {
		end--
	}
	if end == offset {
		_, size := utf8.DecodeRuneInString(s[offset:])
		if size <= 0 {
			size = 1
		}
		end = min(offset+size, len(s))
		return s[offset:end], end
	}
	// Prefer breaking right after a newline in the last 10% of the page when
	// one exists, keeping line-based hunks readable without wasting page budget.
	minBreak := offset + (end-offset)*9/10
	if nl := strings.LastIndexByte(s[minBreak:end], '\n'); nl >= 0 {
		end = minBreak + nl + 1
	}
	return s[offset:end], end
}
