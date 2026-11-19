package loop

import "strings"

// SnapshotDelta is what a provider that sends cumulative snapshots added to
// shown: the part of snapshot after it. ok is false when snapshot does not
// extend shown (a misalignment the caller surfaces); an empty snapshot adds
// nothing and is aligned.
func SnapshotDelta(shown, snapshot string) (delta string, ok bool) {
	switch {
	case snapshot == "":
		return "", true
	case shown == "":
		return snapshot, true
	case strings.HasPrefix(snapshot, shown):
		return snapshot[len(shown):], true
	}
	return "", false
}
