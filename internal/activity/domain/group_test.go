package domain

import "testing"

// Ported from old internal/biz/branch_group_test.go (TestGroupBranches*).
// Requirements under test:
// - a short branch (btw, retry, edit) lists under the line it forked from
// - a branch lists as a line of its own once it grows LineTurns user turns
//   past where it forked; its row is titled after its first turn
// - a line's row is the entry at the end of its continuation: the child at a
//   fork that first reached LineTurns turns, else the longest, else the most
//   recently active
// - a branch that grows long later never takes a line's row
// - a pinned entry always lists as a line's row
// - agent-started entries keep no line
// - hidden messages and task notifications are not turns
// - a line's key holds as the tree grows

func TestGroupBranchesSingleLine(t *testing.T) {
	tr := newMsgTree()
	checkLines(t, tr.group(t, entry{end: tr.chat(0, 5)}), tree0(true))
}

func TestGroupBranchesEmptyBranchListsAtTheRoot(t *testing.T) {
	checkLines(t, newMsgTree().group(t, entry{end: 0}), tree0(true))
}

func TestGroupBranchesBtwStaysUnderTheMainLine(t *testing.T) {
	tr := newMsgTree()
	fork := tr.chat(0, 4)
	btw := tr.chat(fork, 2)
	main := tr.chat(fork, 3)
	// The btw is newer but the main line is deep: it keeps the row.
	checkLines(t, tr.group(t, entry{end: main, minutes: 1}, entry{end: btw, minutes: 2}), tree0(true), tree0(false))
}

func TestGroupBranchesNewWorkListsAtItsThirdTurn(t *testing.T) {
	tr := newMsgTree()
	fork := tr.chat(0, 2)
	main := tr.chat(fork, 3)
	two := tr.chat(fork, 2)
	checkLines(t, tr.group(t, entry{end: main, minutes: 1}, entry{end: two, minutes: 2}), tree0(true), tree0(false))

	first := tr.next // the work's first question
	three := tr.chat(fork, 3)
	checkLines(t, tr.group(t, entry{end: main, minutes: 1}, entry{end: three, minutes: 2}), tree0(true), q(first, true))
}

func TestGroupBranchesRetryThenGoOnFoldsTheOldAnswers(t *testing.T) {
	tr := newMsgTree()
	qn := tr.add(tr.chat(0, 2), "user", true)
	old1 := tr.reply(qn)
	old2 := tr.reply(qn)
	kept := tr.chat(tr.reply(qn), 3)
	checkLines(t, tr.group(t, entry{end: old1, minutes: 1}, entry{end: old2, minutes: 2}, entry{end: kept, minutes: 3}),
		tree0(false), tree0(false), tree0(true))
}

func TestGroupBranchesShallowForkShowsTheLongerThenTheNewest(t *testing.T) {
	tr := newMsgTree()
	tip := tr.chat(0, 3)
	btw := tr.chat(tip, 1)
	main := tr.chat(tip, 1)
	// Equal: the most recently active is the row.
	checkLines(t, tr.group(t, entry{end: btw, minutes: 1}, entry{end: main, minutes: 2}), tree0(false), tree0(true))
	checkLines(t, tr.group(t, entry{end: btw, minutes: 3}, entry{end: main, minutes: 2}), tree0(true), tree0(false))
	// A newer one-off does not take the row from a longer line (row 31).
	main = tr.chat(main, 1)
	checkLines(t, tr.group(t, entry{end: btw, minutes: 3}, entry{end: main, minutes: 2}), tree0(false), tree0(true))
}

func TestGroupBranchesTwoDeepLinesKeepTheFirstAsTheTreeLine(t *testing.T) {
	tr := newMsgTree()
	fork := tr.chat(0, 1)
	main := tr.chat(fork, 3)
	work := tr.next
	other := tr.chat(fork, 4)
	// Newer and longer, the second line still does not take the tree's line.
	checkLines(t, tr.group(t, entry{end: main, minutes: 1}, entry{end: other, minutes: 9}), tree0(true), q(work, true))
}

// Row 26: the older branch grows long later; the row stays with the one
// that reached three turns first, and line 0 keeps its key and title.
func TestGroupBranchesOlderBranchGrowingLongLaterListsOnItsOwn(t *testing.T) {
	tr := newMsgTree()
	fork := tr.chat(0, 2)
	early := tr.next
	aside := tr.chat(fork, 1) // started first, then left
	work := tr.chat(fork, 3)
	checkLines(t, tr.group(t, entry{end: aside, minutes: 1}, entry{end: work, minutes: 2}), tree0(false), tree0(true))

	// Back to the older branch until it is long too: the row stays with work.
	aside = tr.chat(aside, 2)
	checkLines(t, tr.group(t, entry{end: aside, minutes: 9}, entry{end: work, minutes: 2}), q(early, true), tree0(true))
}

func TestGroupBranchesABranchIsLongWhenAnyPathInItIs(t *testing.T) {
	tr := newMsgTree()
	fork := tr.chat(0, 1)
	a := tr.chat(fork, 1)
	late := tr.chat(a, 1)
	early := tr.chat(a, 2) // a is long here first, through this shorter path
	other := tr.next
	b := tr.chat(fork, 3)
	late = tr.chat(late, 2) // a's longest path, long only after b
	got := tr.group(t, entry{end: late, minutes: 9}, entry{end: early, minutes: 1}, entry{end: b, minutes: 5})
	checkLines(t, got, tree0(true), tree0(false), q(other, true))
}

// Row 26: 1 → {2 → 3 → 4 → {5a → 6a → 7a, 5b → 6b → 7b}, 2b, 2c}: the
// asides at 1 list under 5b, long first; 5a, started first, lists alone.
func TestGroupBranchesAsidesBeforeAForkListUnderItsFirstLongBranch(t *testing.T) {
	tr := newMsgTree()
	root := tr.chat(0, 1)
	four := tr.chat(tr.chat(root, 1), 2)
	b := tr.chat(root, 1)
	c := tr.chat(root, 1)
	slowStart := tr.next
	slow := tr.chat(four, 1) // 5a, started first
	fast := tr.chat(four, 3) // 5b, long first
	slow = tr.chat(slow, 2)
	got := tr.group(t, entry{end: b, minutes: 1}, entry{end: c, minutes: 2}, entry{end: slow, minutes: 9}, entry{end: fast, minutes: 5})
	checkLines(t, got, tree0(false), tree0(false), q(slowStart, true), tree0(true))
}
