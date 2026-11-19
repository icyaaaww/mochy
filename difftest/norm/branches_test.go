package norm

import "testing"

func branch(session, created, last string) any {
	return map[string]any{"session_id": session, "created_at": created, "last_message": last}
}

func tree(branches ...any) map[string]any {
	return map[string]any{"http": []any{map[string]any{"body": map[string]any{
		"activities": map[string]any{"t": map[string]any{"version": 1, "branches": branches}}}}}}
}

// The old list sorts a tree's branches by an id that is a hash of the
// request and the new server sorts them oldest first, so a tree is the same whichever
// way its branches are listed, and the ids are numbered by creation.
func TestBranchOrderDoesNotMatter(t *testing.T) {
	a := branch("s-9", "2026-11-12T10:00:00.100000000Z", "first")
	b := branch("s-3", "2026-11-12T10:00:00.200000000Z", "second")
	c := branch("s-5", "2026-11-12T10:00:01Z", "third")
	want := encode(t, Transcript(tree(a, b, c)))
	for name, got := range map[string]map[string]any{
		"newest first": tree(c, b, a),
		"mixed":        tree(b, c, a),
	} {
		if enc := encode(t, Transcript(got)); enc != want {
			t.Errorf("%s:\n got  %s\n want %s", name, enc, want)
		}
	}
}

// Times are compared as times. RFC3339Nano drops trailing zeros, so 0.5s
// is ".5Z" and a nanosecond later ".500000001Z": the later one sorts first
// as text ('Z' follows every digit).
func TestBranchOrderReadsTimesNotText(t *testing.T) {
	early := branch("s-1", "2026-11-12T10:00:00.5Z", "early")
	late := branch("s-2", "2026-11-12T10:00:00.500000001Z", "late")
	if encode(t, Transcript(tree(early, late))) != encode(t, Transcript(tree(late, early))) {
		t.Error("branches compared by their time as text")
	}
}

// What a branch says still compares: only the listing order is dropped.
func TestBranchContentStillCompares(t *testing.T) {
	a := branch("s-1", "2026-11-12T10:00:00Z", "first")
	b := branch("s-2", "2026-11-12T10:00:01Z", "second")
	base := encode(t, Transcript(tree(a, b)))
	for name, other := range map[string]map[string]any{
		"text":    tree(a, branch("s-2", "2026-11-12T10:00:01Z", "changed")),
		"missing": tree(a),
		// the same two texts on the other creation times: a different tree
		"swapped": tree(branch("s-1", "2026-11-12T10:00:00Z", "second"), branch("s-2", "2026-11-12T10:00:01Z", "first")),
	} {
		if encode(t, Transcript(other)) == base {
			t.Errorf("a different tree (%s) compares equal", name)
		}
	}
}

// A golden already holds <ts> for every time; it stays as it is.
func TestBranchOrderKeepsAnAlreadyNormalizedList(t *testing.T) {
	a := branch("<id1>", "<ts>", "second")
	b := branch("<id2>", "<ts>", "first")
	if encode(t, Transcript(tree(a, b))) == encode(t, Transcript(tree(b, a))) {
		t.Error("branches with no time to order by were reordered")
	}
}

// Only a list of branch entries is read oldest first.
func TestBranchOrderOnlyForBranchEntries(t *testing.T) {
	list := func(first, second map[string]any) map[string]any {
		return map[string]any{"http": []any{map[string]any{"body": map[string]any{"messages": []any{first, second}}}}}
	}
	a := map[string]any{"id": "m-1", "text": "a", "created_at": "2026-11-12T10:00:02Z"}
	b := map[string]any{"id": "m-2", "text": "b", "created_at": "2026-11-12T10:00:01Z"}
	if encode(t, Transcript(list(a, b))) == encode(t, Transcript(list(b, a))) {
		t.Error("messages were reordered")
	}
}
