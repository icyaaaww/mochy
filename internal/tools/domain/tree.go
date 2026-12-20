package domain

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Tree defaults and caps.
const (
	DefaultTreeDepth = 2
	MaxTreeDepth     = 5
	TreeMaxEntries   = 200
)

// TreeArgs are the model arguments to Tree.
type TreeArgs struct {
	Path  string `json:"path"`
	Depth *int   `json:"depth"`
}

// EffectiveDepth resolves the requested depth: nil defaults to
// DefaultTreeDepth, values below 1 are rejected, and values above MaxTreeDepth
// clamp to MaxTreeDepth.
func (a TreeArgs) EffectiveDepth() (int, error) {
	if a.Depth == nil {
		return DefaultTreeDepth, nil
	}
	if *a.Depth < 1 {
		return 0, errors.New("depth must be at least 1")
	}
	if *a.Depth > MaxTreeDepth {
		return MaxTreeDepth, nil
	}
	return *a.Depth, nil
}

// TreeNode is one node in a rendered directory tree.
type TreeNode struct {
	Name     string
	IsDir    bool
	Size     int64
	Children []*TreeNode
}

// FormatTree renders root deterministically as an ASCII hierarchy capped at
// maxEntries displayed children. Children are sorted lexically by Name at every
// level so identical directory layouts always produce identical output.
func FormatTree(rootLabel string, root *TreeNode, maxEntries int, truncated bool) string {
	var b strings.Builder
	b.WriteString(rootLabel)
	if root == nil || len(root.Children) == 0 {
		b.WriteString("\n(empty directory)")
		return b.String()
	}
	if maxEntries <= 0 {
		maxEntries = TreeMaxEntries
	}
	printed := 0
	var render func(nodes []*TreeNode, prefix string)
	render = func(nodes []*TreeNode, prefix string) {
		sorted := slices.Clone(nodes)
		slices.SortFunc(sorted, func(a, b *TreeNode) int {
			return cmp.Compare(a.Name, b.Name)
		})
		for i, n := range sorted {
			if printed >= maxEntries {
				truncated = true
				return
			}
			printed++
			last := i == len(sorted)-1
			connector := "├── "
			nextPrefix := prefix + "│   "
			if last {
				connector = "└── "
				nextPrefix = prefix + "    "
			}
			b.WriteByte('\n')
			b.WriteString(prefix)
			b.WriteString(connector)
			b.WriteString(n.Name)
			if n.IsDir {
				b.WriteByte('/')
				if len(n.Children) > 0 {
					render(n.Children, nextPrefix)
				}
			} else {
				b.WriteString("  (")
				b.WriteString(formatTreeSize(n.Size))
				b.WriteByte(')')
			}
		}
	}
	render(root.Children, "")
	if truncated {
		b.WriteString("\n… (truncated; narrow path or lower depth)")
	}
	return b.String()
}

func formatTreeSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	case n < 1024*1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	default:
		return fmt.Sprintf("%.1f GB", float64(n)/(1024*1024*1024))
	}
}
