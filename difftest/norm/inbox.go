package norm

import "slices"

// A snapshot of the inbox has no order of its own: the old query has no
// ORDER BY, the new server lists the pending items before the settled ones. The items
// are read in id order, so the numbering of <inboxN> follows the items and
// not the server's listing.
func inboxItems(x []any) bool {
	if len(x) == 0 {
		return false
	}
	for _, e := range x {
		m, ok := e.(map[string]any)
		if !ok {
			return false
		}
		_, deliver := m["deliver"]
		if _, id := m["id"]; !deliver || !id {
			return false
		}
	}
	return true
}

// byItemID returns the inbox items of x ordered by their numeric id.
func byItemID(x []any) []any {
	out := slices.Clone(x)
	slices.SortStableFunc(out, func(a, b any) int {
		return itemID(a) - itemID(b)
	})
	return out
}

func itemID(v any) int {
	n, _ := integer(v.(map[string]any)["id"])
	return int(n)
}
