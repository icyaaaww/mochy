package domain

import "testing"

// Row 32: a line's key holds as it grows, and a btw inside it stays in it.
func TestGroupBranchesKeyHoldsAsTheLineGrows(t *testing.T) {
	tr := newMsgTree()
	fork := tr.chat(0, 1)
	main := tr.chat(fork, 3)
	work := tr.chat(fork, 3)
	before := tr.group(t, entry{end: main}, entry{end: work})[1].group
	btw := tr.chat(work, 1)
	work = tr.chat(work, 2)
	after := tr.group(t, entry{end: main}, entry{end: work, minutes: 1}, entry{end: btw, minutes: 2})
	if before == "0" || after[1].group != before || after[2].group != before || !after[1].primary || after[2].primary {
		t.Fatalf("before %q after %+v", before, after)
	}
}

// Row 33.
func TestGroupBranchesPinnedEntryIsAlwaysARow(t *testing.T) {
	tr := newMsgTree()
	fork := tr.chat(0, 3)
	main := tr.chat(fork, 3)
	btw := tr.chat(fork, 1)
	// Pinned beside a deep line: a line of its own.
	checkLines(t, tr.group(t, entry{end: main}, entry{end: btw, pinned: true}), tree0(true), q(btw-1, true))

	tr = newMsgTree()
	fork = tr.chat(0, 3)
	btw = tr.chat(fork, 1)
	main = tr.chat(fork, 3)
	// Pinning an aside older than the deep line lists it alone; the line keeps its key and title.
	checkLines(t, tr.group(t, entry{end: main}, entry{end: btw, pinned: true}), tree0(true), q(btw-1, true))

	tr = newMsgTree()
	tip := tr.chat(0, 1)
	a := tr.chat(tip, 1)
	b := tr.chat(tip, 1)
	// Pinned in a shallow fork: it takes the row from the newer entry.
	checkLines(t, tr.group(t, entry{end: a, pinned: true}, entry{end: b, minutes: 5}), tree0(true), tree0(false))
}

// Row 38 half: an agent entry carries neither group nor primary.
func TestGroupBranchesAgentEntriesKeepNoLine(t *testing.T) {
	tr := newMsgTree()
	tip := tr.chat(0, 3)
	user := tr.chat(tip, 1)
	agent := tr.chat(tip, 1)
	// The agent's entry is newer but cannot take the user's row.
	got := tr.group(t, entry{end: user, minutes: 1}, entry{end: agent, minutes: 2, agent: true})
	checkLines(t, got, tree0(true), line{title: "tree"})
}

// Row 36.
func TestGroupBranchesRootRetriesShareOneLine(t *testing.T) {
	tr := newMsgTree()
	first := tr.chat(0, 1)
	again := tr.chat(0, 1)
	kept := tr.chat(0, 4)
	checkLines(t, tr.group(t, entry{end: first}, entry{end: again}, entry{end: kept}), tree0(false), tree0(false), tree0(true))
}

// Row 34: reminders and task notifications between the turns are not
// turns; one more real turn makes the branch a line.
func TestGroupBranchesHiddenMessagesAreNotTurns(t *testing.T) {
	tr := newMsgTree()
	fork := tr.chat(0, 1)
	main := tr.chat(fork, 3)
	first := tr.next
	at := tr.chat(fork, 2)
	for range 3 {
		at = tr.notice(at)
	}
	checkLines(t, tr.group(t, entry{end: main}, entry{end: at}), tree0(true), tree0(false))
	at = tr.chat(at, 1)
	checkLines(t, tr.group(t, entry{end: main}, entry{end: at}), tree0(true), q(first, true))
}

// Row 35.
func TestGroupBranchesEntryWithAGrownTailIsAFork(t *testing.T) {
	tr := newMsgTree()
	tip := tr.chat(0, 2)
	grown := tr.chat(tip, 3)
	// A run still writes the entry at tip while a deep branch grew from it.
	checkLines(t, tr.group(t, entry{end: tip, minutes: 5}, entry{end: grown, minutes: 1}), tree0(false), tree0(true))
}

// Row 37: a line started elsewhere is titled after its first turn by the
// tree-title rule.
func TestLineTitleFollowsTheTreeTitleRule(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{"", ""},
		{"u2'", "u2'"},
		{"exactly fifteen", "exactly fifteen"},
		{"sixteen runes!!!", "sixteen runes!!..."},
		{"一二三四五六七八九十一二三四五六", "一二三四五六七八九十一二三四五..."},
	} {
		if got := lineTitle(c.text); got != c.want {
			t.Errorf("lineTitle(%q) = %q, want %q", c.text, got, c.want)
		}
	}
}
