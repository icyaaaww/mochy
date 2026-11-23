package sse

import (
	"github.com/mochyai/mochy/internal/agui"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
)

// CodeCancelled is the RUN_ERROR code emitted when a run ends with Cancelled.
const CodeCancelled agui.FailureKind = "cancelled"

const cancelledText = "run was cancelled"

// Terminal maps an execution Outcome to its terminal AG-UI event.
// Cancelled always emits RUN_ERROR(cancelled), never RUN_FINISHED.
func Terminal(o execdomain.Outcome, thread, run string) agui.Event {
	switch o.Status {
	case execdomain.Completed:
		return agui.NewRunFinished(thread, run)
	case execdomain.Cancelled:
		return agui.NewRunError(CodeCancelled, cancelledText)
	case execdomain.Interrupted:
		return agui.NewRunError(agui.FailureInterrupted, o.Reason)
	}
	kind := o.FailureKind
	if kind == "" {
		kind = agui.FailureInternal
	}
	return agui.NewRunError(kind, o.Reason)
}
