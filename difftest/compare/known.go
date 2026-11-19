package compare

import "strings"

// KnownNew lists differences that are not decided (those are in Registry)
// but known: each names the work that removes it. A difference the new server added over
// the old system is not listed, it is fixed (intended.go); the release gate
// needs this list empty. They
// apply after Registry, on tool pairs (PairTools), and are reported apart.
// An entry that applies nowhere in a full make diff fails it: the new server has caught
// up there, so the entry goes.
var KnownNew []Intended

func str(s string) string { return show(s) }

// KnownReport is one line per applied known difference, "" for none.
func KnownReport(applied []Applied) string {
	lines := make([]string, len(applied))
	for i, a := range applied {
		lines[i] = a.label("known new-server difference")
	}
	return strings.Join(lines, "\n")
}
