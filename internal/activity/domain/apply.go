package domain

import (
	"slices"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// apply folds one fact into its branch's Entry; ok is false when nothing
// changed.
func apply(e Entry, f Fact) (Entry, bool) {
	ok := true
	switch f := f.(type) {
	case MessageCommitted:
		e = commit(e, f)
	case TitleSet:
		if e.Title == f.Title && (f.Source == "" || e.TitleSource == f.Source) {
			ok = false
			break
		}
		e.PreviousTitles = RecordPreviousTitle(e.PreviousTitles, e.Title, f.Title)
		e.Title = f.Title
		if f.Source != "" {
			e.TitleSource = f.Source
		}
	case PinSet:
		ok = e.Pinned != f.Pinned
		e.Pinned = f.Pinned
	case RunStarted:
		ok = f.Run != "" && f.Run != e.ActiveRunID && !e.starting(f.Run)
		switch {
		case !ok:
		case e.ActiveRunID == "" && len(e.PendingInputs) > 0:
			e.Starting = &f
		default:
			e = begin(e, f)
		}
	case RunEnded:
		if e.starting(f.Run) {
			e = begin(e, *e.Starting)
		}
		if ok = f.Run != "" && f.Run == e.ActiveRunID; ok {
			e.LastEndedSeq++
			e.Runs = endRun(e.Runs, f, e.LastEndedSeq, e.VisibleNo)
			e.ActiveRunID, e.PendingQuestions = "", nil
		}
	case QuestionAsked:
		if e.starting(f.RootRun) {
			e = begin(e, *e.Starting)
		}
		if ok = e.ActiveRunID != "" && f.RootRun == e.ActiveRunID; ok {
			e.PendingQuestions, ok = addID(e.PendingQuestions, f.Question)
		}
	case QuestionSettled:
		e.PendingQuestions, ok = dropID(e.PendingQuestions, f.Question)
	case InboxPending:
		e.PendingInputs, ok = addID(e.PendingInputs, f.Item)
	case InboxSettled:
		e.PendingInputs, ok = dropID(e.PendingInputs, f.Item)
		if e.starting(f.Run) {
			e = begin(e, *e.Starting)
		}
	default:
		ok = false
	}
	return e, ok
}

// begin puts run f on the branch. The questions of a previous run cannot
// outlive it (D-act-28).
func begin(e Entry, f RunStarted) Entry {
	e.ActiveRunID, e.PendingQuestions, e.Starting = f.Run, nil, nil
	e.Runs = startRun(e.Runs, f)
	return e
}

func (e Entry) starting(r kernel.RunID) bool {
	return r != "" && e.Starting != nil && e.Starting.Run == r
}

// commit folds an append batch. Only a node that said something updates
// the preview: tool results (a stopped call's error included), hidden
// nodes and tool-call-only rounds do not (code:conversation#15).
func commit(e Entry, f MessageCommitted) Entry {
	if len(f.Nodes) == 0 {
		return e
	}
	e.HeadSeq = max(e.HeadSeq, f.Head)
	e.OwnNodes += len(f.Nodes)
	if at := f.At.UTC(); at.After(e.LastActivityAt) {
		e.LastActivityAt = at
	}
	e.Spans, e.Turns = slices.Clone(e.Spans), slices.Clone(e.Turns)
	for _, n := range f.Nodes {
		if n.Role != wire.RoleInjection {
			e.MaxNo = max(e.MaxNo, n.No)
		}
		e.Spans = addNo(e.Spans, n.No)
		if n.Turn {
			e.Turns = append(e.Turns, TurnMark{No: n.No, Title: lineTitle(n.Preview), Source: wire.TitleAuto})
		}
		if !n.Visible {
			continue
		}
		e.VisibleNo = max(e.VisibleNo, n.No)
		if n.Preview != "" {
			e.Preview = NewPreview(string(n.Role), n.Preview)
		}
		if r := n.Responder; r != nil && n.Role == wire.RoleAssistant {
			e.Marks = addMark(e.Marks, n.No, Responder{Agent: r.Agent, Mode: r.Mode, Model: r.Model, Upstream: r.Upstream})
		}
	}
	return e
}

// addNo adds no to the ascending runs; a branch's numbers come in
// commit order, so it extends the last run or starts a new one.
func addNo(spans []NoSpan, no int64) []NoSpan {
	n := len(spans)
	switch {
	case n > 0 && no <= spans[n-1].To:
	case n > 0 && no == spans[n-1].To+1:
		spans[n-1].To = no
	default:
		spans = append(spans, NoSpan{From: no, To: no})
	}
	return spans
}
