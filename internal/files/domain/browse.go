package domain

import (
	"cmp"
	"slices"
	"strings"
)

// Browsed is one directory of the cloud space as the user's pages show it:
// its subdirectories first, by path, then its files, the newest first.
type Browsed struct {
	Dirs    []Path
	Entries []EntryView
}

// Browse orders dirs and entries as the old cloud space listing did:
// folders before files, files by when they last changed, newest first.
// Ties, and folders, which carry no time, go by path so a page boundary
// stays put.
func Browse(dirs []Path, entries []EntryView) Browsed {
	b := Browsed{Dirs: slices.Clone(dirs), Entries: slices.Clone(entries)}
	slices.SortFunc(b.Dirs, func(x, y Path) int { return strings.Compare(x.s, y.s) })
	slices.SortStableFunc(b.Entries, func(x, y EntryView) int {
		return cmp.Or(y.Modified.Compare(x.Modified), strings.Compare(x.Path.s, y.Path.s))
	})
	return b
}

// NameMatches reports whether p's last segment holds q, letter case
// ignored: the old cloud space search.
func NameMatches(p Path, q string) bool {
	return strings.Contains(strings.ToLower(p.Base()), strings.ToLower(q))
}
