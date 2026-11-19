package domain

import (
	"fmt"
	"slices"
	"strings"
)

// WorkspaceDiff is the workspace against its baseline: Status has one
// "<A|M|D>\t<path>" line per changed file, Unified the changes as a
// unified diff with three lines of context, without index lines.
type WorkspaceDiff struct{ Status, Unified string }

// Changed reports whether any file differs from the baseline.
func (d WorkspaceDiff) Changed() bool { return d.Status != "" }

// DiffFiles compares cur with base, both path to content, paths sorted.
func DiffFiles(base, cur map[string][]byte) WorkspaceDiff {
	var paths []string
	for p := range base {
		paths = append(paths, p)
	}
	for p := range cur {
		if _, ok := base[p]; !ok {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	var status, unified strings.Builder
	for _, p := range paths {
		old, inOld := base[p]
		now, inNew := cur[p]
		switch {
		case inOld && inNew && string(old) == string(now):
			continue
		case !inOld:
			fmt.Fprintf(&status, "A\t%s\n", p)
			fmt.Fprintf(&unified, "diff --git a/%s b/%s\nnew file mode 100644\n--- /dev/null\n+++ b/%s\n", p, p, p)
		case !inNew:
			fmt.Fprintf(&status, "D\t%s\n", p)
			fmt.Fprintf(&unified, "diff --git a/%s b/%s\ndeleted file mode 100644\n--- a/%s\n+++ /dev/null\n", p, p, p)
		default:
			fmt.Fprintf(&status, "M\t%s\n", p)
			fmt.Fprintf(&unified, "diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n", p, p, p, p)
		}
		unified.WriteString(hunks(lines(string(old)), lines(string(now))))
	}
	return WorkspaceDiff{status.String(), strings.ToValidUTF8(unified.String(), "�")}
}

// lines splits s after each newline; the last line may lack one.
func lines(s string) []string {
	parts := strings.SplitAfter(s, "\n")
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

type edit struct {
	kind byte // ' ', '-' or '+'
	text string
}

// editScript is a shortest edit script from a to b (Myers), after the
// common prefix and suffix are taken out.
func editScript(a, b []string) []edit {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	var out []edit
	for _, l := range a[:pre] {
		out = append(out, edit{' ', l})
	}
	out = append(out, myers(a[pre:len(a)-suf], b[pre:len(b)-suf])...)
	for _, l := range a[len(a)-suf:] {
		out = append(out, edit{' ', l})
	}
	return out
}

func myers(a, b []string) []edit {
	n, m := len(a), len(b)
	off := n + m
	v := make([]int, 2*off+2)
	var trace [][]int
	d := 0
search:
	for ; d <= n+m; d++ {
		trace = append(trace, slices.Clone(v))
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || k != d && v[off+k-1] < v[off+k+1] {
				x = v[off+k+1]
			} else {
				x = v[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x, y = x+1, y+1
			}
			v[off+k] = x
			if x >= n && y >= m {
				break search
			}
		}
	}
	var rev []edit
	x, y := n, m
	for ; d > 0; d-- {
		pv := trace[d]
		k := x - y
		var pk int
		if k == -d || k != d && pv[off+k-1] < pv[off+k+1] {
			pk = k + 1
		} else {
			pk = k - 1
		}
		px := pv[off+pk]
		py := px - pk
		for x > px && y > py {
			x, y = x-1, y-1
			rev = append(rev, edit{' ', a[x]})
		}
		if x == px {
			y--
			rev = append(rev, edit{'+', b[y]})
		} else {
			x--
			rev = append(rev, edit{'-', a[x]})
		}
	}
	for x > 0 && y > 0 {
		x, y = x-1, y-1
		rev = append(rev, edit{' ', a[x]})
	}
	slices.Reverse(rev)
	return rev
}

// hunks renders the edit script from a to b with three lines of context.
func hunks(a, b []string) string {
	const context = 3
	es := editScript(a, b)
	var out strings.Builder
	for i := 0; i < len(es); {
		if es[i].kind == ' ' {
			i++
			continue
		}
		// Changes closer than twice the context share a hunk.
		last := i
		for j := i + 1; j < len(es) && j-last <= 2*context; j++ {
			if es[j].kind != ' ' {
				last = j
			}
		}
		start, end := max(i-context, 0), min(last+1+context, len(es))
		oldLine, newLine := 1, 1
		for _, e := range es[:start] {
			if e.kind != '+' {
				oldLine++
			}
			if e.kind != '-' {
				newLine++
			}
		}
		oldN, newN := 0, 0
		var body strings.Builder
		for _, e := range es[start:end] {
			if e.kind != '+' {
				oldN++
			}
			if e.kind != '-' {
				newN++
			}
			body.WriteByte(e.kind)
			body.WriteString(e.text)
			if !strings.HasSuffix(e.text, "\n") {
				body.WriteString("\n\\ No newline at end of file\n")
			}
		}
		fmt.Fprintf(&out, "@@ -%s +%s @@\n%s", span(oldLine, oldN), span(newLine, newN), body.String())
		i = end
	}
	return out.String()
}

func span(line, n int) string {
	switch n {
	case 0:
		return fmt.Sprintf("%d,0", line-1)
	case 1:
		return fmt.Sprint(line)
	}
	return fmt.Sprintf("%d,%d", line, n)
}
