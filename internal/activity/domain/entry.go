package domain

import (
	"slices"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// PreviewMaxRunes bounds Preview.Text.
const PreviewMaxRunes = 200

// MaxPreviousTitles bounds how many former titles one entry retains for search.
const MaxPreviousTitles = 10

// Preview is the last message that said something, truncated.
type Preview struct {
	Role string
	Text string
}

// NewPreview cuts text to PreviewMaxRunes runes, on a rune boundary.
func NewPreview(role, text string) Preview {
	n := 0
	for i := range text {
		if n == PreviewMaxRunes {
			text = text[:i]
			break
		}
		n++
	}
	return Preview{Role: role, Text: text}
}

// Entry is the projection row of one branch, listed or not. It is rebuilt
// from facts alone and holds no user-written state; read state lives in
// ReadReceipt (D-act-2). Listed is derived from the whole tree by Fold.
type Entry struct {
	Owner          kernel.OwnerID
	Tree           kernel.TreeID
	Branch         kernel.BranchID
	Parent         kernel.BranchID
	Origin         Origin
	Spawn          *Spawn
	Title          string
	TitleSource    wire.TitleSource
	Pinned         bool
	Preview        Preview
	CreatedAt      time.Time
	LastActivityAt time.Time
	// ForkAt is the node the branch grows from, ForkNo its message number.
	ForkAt wire.NodeRef
	ForkNo int64
	// HeadSeq is the seq of the branch's last own node, OwnNodes how many
	// it has, MaxNo the largest message number among them except
	// injections (hidden context history leaves out), VisibleNo the
	// largest among its visible user and assistant nodes.
	HeadSeq   kernel.Seq
	OwnNodes  int
	MaxNo     int64
	VisibleNo int64
	// ActiveRunID is the run currently on the branch, if any.
	ActiveRunID kernel.RunID
	// Starting is a run admitted to deliver PendingInputs, held until it
	// claims one: the old server started a run and appended its message
	// together, so the list never showed one without the other.
	Starting *RunStarted
	// PendingQuestions is sorted and empty whenever ActiveRunID is empty.
	PendingQuestions []QuestionID
	// PendingInputs are the pending user_message inbox items, sorted.
	PendingInputs []InputID
	Runs          []RunRecord
	// LastEndedSeq counts the branch's ended runs; read marks compare
	// against it.
	LastEndedSeq kernel.Seq
	Marks        []ResponderMark
	// Inherited are the ancestors' responder marks up to the fork point.
	Inherited []ResponderMark
	Listed    bool
	// Spans are the branch's own message numbers as ascending runs, Turns
	// its own user turns in order: what grouping reads of the tree.
	Spans []NoSpan
	Turns []TurnMark
	// Group is the line the listed entry shows under within its tree,
	// Primary marks the line's own row, LineTitle names a line other than
	// the tree's first. All are unset on a delegated entry (Regroup).
	Group     string
	Primary   bool
	LineTitle string
	// PreviousTitles keeps distinct prior titles (newest first, up to
	// MaxPreviousTitles) so sidebar search still finds renamed sessions.
	PreviousTitles []string
}

// NoSpan is a run of consecutive message numbers, From to To inclusive.
type NoSpan struct{ From, To int64 }

// TurnMark is one user turn: its message number, the title it gives a line it
// starts, and who set that title (empty treated as auto for older stored rows).
type TurnMark struct {
	No     int64
	Title  string
	Source wire.TitleSource
}

// DisplayTitle is the title the list shows: the line's own, else the
// entry's.
func DisplayTitle(e Entry) string {
	if e.LineTitle != "" {
		return e.LineTitle
	}
	return e.Title
}

// RecordPreviousTitle updates prev when a displayed title changes from
// oldTitle to newTitle: newTitle is removed from prev if present, oldTitle is
// prepended when non-empty and distinct from newTitle, duplicates are dropped,
// and the list is capped at MaxPreviousTitles.
func RecordPreviousTitle(prev []string, oldTitle, newTitle string) []string {
	oldTitle = strings.TrimSpace(oldTitle)
	newTitle = strings.TrimSpace(newTitle)
	var out []string
	if oldTitle != "" && newTitle != "" && oldTitle != newTitle {
		out = append(out, oldTitle)
	}
	for _, t := range prev {
		t = strings.TrimSpace(t)
		if t == "" || t == newTitle || slices.Contains(out, t) {
			continue
		}
		out = append(out, t)
		if len(out) >= MaxPreviousTitles {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// tip is what the leaf rule of msg/wire reads about the branch.
func (e Entry) tip() wire.BranchTip {
	t := wire.BranchTip{Branch: e.Branch, ForkAt: e.ForkAt, Running: e.ActiveRunID != ""}
	if e.OwnNodes > 0 {
		t.Tail = wire.NodeRef{Branch: e.Branch, Seq: e.HeadSeq}
	}
	return t
}

// PathEnd is the last message on the branch's path: its own last, else the
// one it grows from, else 0 (code:conversation#16). An injection is never
// the end: a branch whose own nodes are all injections ends where an empty
// one does.
func PathEnd(e Entry) int64 {
	if e.MaxNo > 0 {
		return e.MaxNo
	}
	return e.ForkNo
}

// EntryStatus is derived, never stored.
type EntryStatus string

const (
	StatusIdle          EntryStatus = "idle"
	StatusRunning       EntryStatus = "running"
	StatusAwaitingInput EntryStatus = "awaiting_input"
)

// Status looks at ActiveRunID first, then at the pending questions.
func Status(e Entry) EntryStatus {
	switch {
	case e.ActiveRunID == "":
		return StatusIdle
	case len(e.PendingQuestions) > 0:
		return StatusAwaitingInput
	}
	return StatusRunning
}

func addID[T ~string](s []T, id T) ([]T, bool) {
	i, has := slices.BinarySearch(s, id)
	if has {
		return s, false
	}
	return slices.Insert(slices.Clone(s), i, id), true
}

func dropID[T ~string](s []T, id T) ([]T, bool) {
	i, has := slices.BinarySearch(s, id)
	if !has {
		return s, false
	}
	return slices.Delete(slices.Clone(s), i, i+1), true
}
