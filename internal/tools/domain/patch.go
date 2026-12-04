package domain

import (
	"crypto/sha256"
	"fmt"
	"strings"
)

// Bounds of an external change's diff, checked before the quadratic diff
// runs: at most DiffInputLimit bytes of both texts and 250000 line pairs,
// and a preview of at most 6000 bytes.
const (
	DiffInputLimit = 64 << 10
	diffCellLimit  = 250_000
	diffPreview    = 6_000
)

// SeenText is the normalized text of a file at a version the model saw.
// Text over DiffInputLimit is not kept, since no diff from it is shown;
// large says so, and its hash still tells an equal text.
type SeenText struct {
	Text  string
	large bool
	sum   [sha256.Size]byte
}

// Seen is the SeenText of text.
func Seen(text string) SeenText {
	if len(text) > DiffInputLimit {
		return SeenText{large: true, sum: sha256.Sum256([]byte(text))}
	}
	return SeenText{Text: text}
}

func (s SeenText) equals(text string) bool {
	if s.large {
		return len(text) > DiffInputLimit && s.sum == sha256.Sum256([]byte(text))
	}
	return s.Text == text
}

// ChangedNotice is the note for a file whose version moved past the one the
// model saw, followed by the changes from what it saw to content, the
// file's normalized text; seen is nil when that text is not known. It is
// "" when the texts are equal: only line endings or a BOM changed.
func ChangedNotice(seen *SeenText, content string) string {
	if seen == nil {
		return FileChangedNote + " " + ChangesNotShown
	}
	if seen.equals(content) {
		return ""
	}
	return FileChangedNote + " Here are the changes:\n" + boundedPatch(*seen, content)
}

// boundedPatch is the unified diff from seen to content within the bounds.
func boundedPatch(seen SeenText, content string) string {
	if seen.large || len(seen.Text)+len(content) > DiffInputLimit ||
		(strings.Count(seen.Text, "\n")+2)*(strings.Count(content, "\n")+2) > diffCellLimit {
		return "[Diff too large to show. Use Read to inspect the current file.]"
	}
	patch := formatHunks(hunks(diffLines(splitLines(seen.Text), splitLines(content)), 3))
	if patch == "" {
		return "[Only the final newline changed.]"
	}
	if len(patch) > diffPreview {
		return Preview(patch, diffPreview) + "\n[Diff preview truncated. Use Read to inspect the current file.]"
	}
	return patch
}

// splitLines splits text into lines; a final newline adds no empty line.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// lineOp is one line of a diff: ' ' kept, '-' deleted, '+' inserted.
type lineOp struct {
	kind byte
	line string
}

// diffLines is the line diff of a to b along a longest common
// subsequence, the one backtracking from the ends finds; deletions come
// before insertions between two kept lines.
func diffLines(a, b []string) []lineOp {
	var ops []lineOp
	i, j := 0, 0
	for _, m := range lcs(a, b) {
		for ; i < m[0]; i++ {
			ops = append(ops, lineOp{'-', a[i]})
		}
		for ; j < m[1]; j++ {
			ops = append(ops, lineOp{'+', b[j]})
		}
		ops = append(ops, lineOp{' ', a[i]})
		i, j = i+1, j+1
	}
	for ; i < len(a); i++ {
		ops = append(ops, lineOp{'-', a[i]})
	}
	for ; j < len(b); j++ {
		ops = append(ops, lineOp{'+', b[j]})
	}
	return ops
}

// lcs is the index pairs of a longest common subsequence of a and b, in
// order.
func lcs(a, b []string) [][2]int {
	dp := make([][]int, len(a)+1)
	for i := range dp {
		dp[i] = make([]int, len(b)+1)
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				dp[i][j] = dp[i-1][j-1] + 1
			} else {
				dp[i][j] = max(dp[i-1][j], dp[i][j-1])
			}
		}
	}
	out := make([][2]int, dp[len(a)][len(b)])
	for i, j, k := len(a), len(b), len(out)-1; i > 0 && j > 0; {
		switch {
		case a[i-1] == b[j-1]:
			out[k] = [2]int{i - 1, j - 1}
			i, j, k = i-1, j-1, k-1
		case dp[i-1][j] >= dp[i][j-1]:
			i--
		default:
			j--
		}
	}
	return out
}

// hunk is ops[start:end] with the 1-based lines it starts at.
type hunk struct {
	ops                []lineOp
	oldStart, newStart int
}

// hunks groups the changed runs of ops with context lines around each,
// merging runs whose context touches.
func hunks(ops []lineOp, context int) []hunk {
	var spans [][2]int
	for i := 0; i < len(ops); {
		if ops[i].kind == ' ' {
			i++
			continue
		}
		end := i
		for end < len(ops) && ops[end].kind != ' ' {
			end++
		}
		from, to := max(i-context, 0), min(end+context, len(ops))
		if n := len(spans); n > 0 && from <= spans[n-1][1] {
			spans[n-1][1] = to
		} else {
			spans = append(spans, [2]int{from, to})
		}
		i = end
	}
	out := make([]hunk, len(spans))
	oldLine, newLine, at := 1, 1, 0
	for k, s := range spans {
		for ; at < s[0]; at++ {
			oldLine, newLine = advance(ops[at].kind, oldLine, newLine)
		}
		out[k] = hunk{ops: ops[s[0]:s[1]], oldStart: oldLine, newStart: newLine}
	}
	return out
}

func advance(kind byte, oldLine, newLine int) (int, int) {
	if kind != '+' {
		oldLine++
	}
	if kind != '-' {
		newLine++
	}
	return oldLine, newLine
}

// formatHunks is the unified diff text of hs, "" for none.
func formatHunks(hs []hunk) string {
	var b strings.Builder
	for k, h := range hs {
		if k > 0 {
			b.WriteByte('\n')
		}
		oldN, newN := 0, 0
		for _, op := range h.ops {
			oldN, newN = advance(op.kind, oldN, newN)
		}
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@", h.oldStart, oldN, h.newStart, newN)
		for _, op := range h.ops {
			b.WriteString("\n" + string(op.kind) + op.line)
		}
	}
	return b.String()
}
