package norm

import (
	"encoding/json"
	"testing"
)

func item(id, text string) any {
	return map[string]any{"id": json.Number(id), "deliver": "next_call", "message": map[string]any{"content": text}}
}

func snapshot(items ...any) map[string]any {
	return map[string]any{"http": []any{map[string]any{"body": map[string]any{"items": items}}}}
}

// The old query lists an inbox in no order and the new server lists the pending items
// first, so an inbox snapshot is the same whichever way it is listed, and
// <inboxN> numbers the items by id.
func TestInboxSnapshotOrderDoesNotMatter(t *testing.T) {
	want := encode(t, Transcript(snapshot(item("9", "a"), item("10", "b"), item("11", "c"))))
	for name, got := range map[string]map[string]any{
		"settled first":    snapshot(item("11", "c"), item("9", "a"), item("10", "b")),
		"newest first":     snapshot(item("11", "c"), item("10", "b"), item("9", "a")),
		"another id range": snapshot(item("20", "b"), item("19", "a"), item("21", "c")),
	} {
		if enc := encode(t, Transcript(got)); enc != want {
			t.Errorf("%s:\n got  %s\n want %s", name, enc, want)
		}
	}
}

// Ids are numbers: 9 comes before 10, so the first listed is <inbox1> as
// it is for ids 1 and 2.
func TestInboxSnapshotOrdersIDsAsNumbers(t *testing.T) {
	want := encode(t, Transcript(snapshot(item("1", "first"), item("2", "second"))))
	for _, got := range []map[string]any{
		snapshot(item("9", "first"), item("10", "second")),
		snapshot(item("10", "second"), item("9", "first")),
	} {
		if enc := encode(t, Transcript(got)); enc != want {
			t.Errorf("ids 9 and 10 ordered as text:\n got  %s\n want %s", enc, want)
		}
	}
}

func TestInboxSnapshotContentStillCompares(t *testing.T) {
	base := encode(t, Transcript(snapshot(item("1", "a"), item("2", "b"))))
	for name, other := range map[string]map[string]any{
		"text":    snapshot(item("1", "a"), item("2", "x")),
		"swapped": snapshot(item("1", "b"), item("2", "a")),
		"missing": snapshot(item("1", "a")),
	} {
		if encode(t, Transcript(other)) == base {
			t.Errorf("a different snapshot (%s) compares equal", name)
		}
	}
}

// Only an inbox snapshot is read in id order: other lists keep theirs. An
// id is a placeholder by its first appearance, so the elements move whole.
func TestOtherListsKeepTheirOrder(t *testing.T) {
	list := func(first, second map[string]any) map[string]any {
		return map[string]any{"http": []any{map[string]any{"body": map[string]any{"messages": []any{first, second}}}}}
	}
	a := map[string]any{"id": json.Number("1"), "text": "a"}
	b := map[string]any{"id": json.Number("2"), "text": "b"}
	if encode(t, Transcript(list(a, b))) == encode(t, Transcript(list(b, a))) {
		t.Fatal("messages in another order compare equal")
	}
}
