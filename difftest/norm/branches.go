package norm

import (
	"slices"
	"time"
)

// The branches of a tree in the activity list have no order of their own
// to compare. The old query sorts them by session id, which for a branch
// opened by a chat request is a hash of the request (user, run id, body):
// stable for a script, but no rule. The new server lists them oldest first
// (host/compat/activity treeView). The branches are read oldest first, so
// the numbering of the ids follows the branches and not the listing.
func branchEntries(x []any) bool {
	if len(x) < 2 {
		return false
	}
	for _, e := range x {
		m, ok := e.(map[string]any)
		if !ok {
			return false
		}
		if _, id := m["session_id"]; !id {
			return false
		}
		if _, at := m["created_at"].(string); !at {
			return false
		}
	}
	return true
}

// byCreation returns the branches of x oldest first; branches created at the
// same instant, or with a time that does not parse, keep their order.
func byCreation(x []any) []any {
	out := slices.Clone(x)
	slices.SortStableFunc(out, func(a, b any) int {
		return createdAt(a).Compare(createdAt(b))
	})
	return out
}

func createdAt(v any) time.Time {
	s, _ := v.(map[string]any)["created_at"].(string)
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}
