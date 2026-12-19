package domain

import (
	"cmp"
	"slices"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// LineTitleTarget describes how a branch is titled in the sidebar: either on
// the tree's primary line (IsForkedLine == false) or on an independent forked
// line (IsForkedLine == true, starting at FirstTurnNo).
type LineTitleTarget struct {
	Owner        kernel.OwnerID
	Tree         kernel.TreeID
	Branch       kernel.BranchID
	IsForkedLine bool
	// AutoEligible is true only on a line's primary branch; secondary short
	// forks under a line never drive automatic title summarization.
	AutoEligible bool
	FirstTurnNo  int64
	LineTurns    int
	CurrentTitle string
	Source       wire.TitleSource
}

// InspectLineForTitle inspects branch b within all Entries of its tree and
// reports its line classification, user-turn count on that line, and current
// title metadata. Delegated or missing branches return ok == false.
func InspectLineForTitle(rows []Entry, b kernel.BranchID) (LineTitleTarget, bool) {
	tree := make(map[kernel.BranchID]Entry, len(rows))
	for _, r := range rows {
		tree[r.Branch] = r
	}
	e, ok := tree[b]
	if !ok || e.Origin == OriginDelegation || !e.Listed {
		return LineTitleTarget{}, false
	}
	marks := lineMarks(tree)
	m := marks[b]
	turns := pathTurnNos(tree, b)
	if m.group != "" && m.group != "0" && m.firstTurnNo > 0 {
		count := 0
		for _, no := range turns {
			if no >= m.firstTurnNo {
				count++
			}
		}
		src := m.firstTurnSource
		if src == "" {
			src = wire.TitleAuto
		}
		curTitle := m.title
		if curTitle == "" && m.primaryBranch != "" {
			curTitle = marks[m.primaryBranch].title
		}
		if curTitle == "" {
			curTitle = e.LineTitle
		}
		return LineTitleTarget{
			Owner:        e.Owner,
			Tree:         e.Tree,
			Branch:       b,
			IsForkedLine: true,
			AutoEligible: m.primary,
			FirstTurnNo:  m.firstTurnNo,
			LineTurns:    count,
			CurrentTitle: curTitle,
			Source:       src,
		}, true
	}
	return LineTitleTarget{
		Owner:        e.Owner,
		Tree:         e.Tree,
		Branch:       b,
		IsForkedLine: false,
		AutoEligible: m.primary,
		LineTurns:    len(turns),
		CurrentTitle: e.Title,
		Source:       cmp.Or(e.TitleSource, wire.TitleAuto),
	}, true
}

// pathTurnNos collects all user turn message numbers along b's path from the
// tree root, stopping at each ancestor's ForkNo.
func pathTurnNos(tree map[kernel.BranchID]Entry, b kernel.BranchID) []int64 {
	var nos []int64
	limit := int64(0)
	cur := b
	visited := make(map[kernel.BranchID]bool, len(tree))
	for cur != "" && !visited[cur] {
		visited[cur] = true
		e, ok := tree[cur]
		if !ok {
			break
		}
		for _, t := range e.Turns {
			if limit == 0 || t.No <= limit {
				nos = append(nos, t.No)
			}
		}
		if e.ForkNo == 0 || e.ForkAt.Branch == "" {
			break
		}
		limit = e.ForkNo
		cur = e.ForkAt.Branch
	}
	return nos
}

// applyLineTitle updates the starting TurnMark of the forked independent line
// containing b, enforcing source precedence (auto < tool < user) and recording
// the replaced title into PreviousTitles on the line's primary entry. It
// returns true when b sits on a titled forked line (even if the write was a
// ranked no-op).
func applyLineTitle(tree map[kernel.BranchID]Entry, touched map[kernel.BranchID]bool,
	b kernel.BranchID, title string, source wire.TitleSource) bool {
	marks := lineMarks(tree)
	m, ok := marks[b]
	if !ok || m.group == "" || m.group == "0" || m.firstTurnBranch == "" || m.firstTurnNo == 0 {
		return false
	}
	owner, ok := tree[m.firstTurnBranch]
	if !ok {
		return false
	}
	idx, found := slices.BinarySearchFunc(owner.Turns, m.firstTurnNo, func(t TurnMark, no int64) int {
		return cmp.Compare(t.No, no)
	})
	if !found {
		return false
	}
	cur := owner.Turns[idx]
	curSrc := cur.Source
	if curSrc == "" {
		curSrc = wire.TitleAuto
	}
	if source != "" && wire.TitleSourceRank(source) < wire.TitleSourceRank(curSrc) {
		return true
	}
	nextSrc := source
	if nextSrc == "" {
		nextSrc = curSrc
	}
	if cur.Title == title && cur.Source == nextSrc {
		return true
	}
	turns := slices.Clone(owner.Turns)
	turns[idx] = TurnMark{No: cur.No, Title: title, Source: nextSrc}
	owner.Turns = turns
	tree[m.firstTurnBranch] = owner
	touched[m.firstTurnBranch] = true

	primary := m.primaryBranch
	if primary == "" {
		primary = b
	}
	if pe, ok := tree[primary]; ok {
		oldTitle := marks[primary].title
		if oldTitle == "" {
			oldTitle = pe.LineTitle
		}
		if oldTitle != "" && oldTitle != title {
			pe.PreviousTitles = RecordPreviousTitle(pe.PreviousTitles, oldTitle, title)
			tree[primary] = pe
			touched[primary] = true
		}
	}
	return true
}
