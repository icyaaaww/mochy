package sse

import (
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

// CodeCancelled is the RUN_ERROR code emitted when a run ends with Cancelled.
const CodeCancelled runevent.FailureKind = "cancelled"

const cancelledText = "run was cancelled"

// Terminal maps an execution Outcome to its terminal AG-UI event.
// Cancelled always emits RUN_ERROR(cancelled), never RUN_FINISHED.
func Terminal(o execdomain.Outcome, thread, run string) runevent.Event {
	switch o.Status {
	case execdomain.Completed:
		return runevent.NewRunFinished(thread, run)
	case execdomain.Cancelled:
		return runevent.NewRunError(CodeCancelled, cancelledText)
	case execdomain.Interrupted:
		return runevent.NewRunError(runevent.FailureInterrupted, o.Reason)
	}
	kind := o.FailureKind
	if kind == "" {
		kind = runevent.FailureInternal
	}
	return runevent.NewRunError(kind, o.Reason)
}
