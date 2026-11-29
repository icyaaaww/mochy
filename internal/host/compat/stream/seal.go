package stream

import (
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

// Old RUN_ERROR codes of a run's end.
const (
	CodeCancelled  runevent.FailureKind = "cancelled"
	CodeInternal   runevent.FailureKind = "internal_error"
	CodeUpstream   runevent.FailureKind = "upstream_error"
	CodeIncomplete runevent.FailureKind = "output_incomplete"
)

// cancelledText is the old message of a user stop.
const cancelledText = "run was cancelled"

// failureCodes maps the native failure kinds the old client knows by another
// name; every other kind keeps its own (the business kinds) unless it is
// listed as internal.
var failureCodes = map[runevent.FailureKind]runevent.FailureKind{
	runevent.FailureAuth:            CodeUpstream,
	runevent.FailureRateLimited:     CodeUpstream,
	runevent.FailureQuota:           CodeUpstream,
	runevent.FailureUnavailable:     CodeUpstream,
	runevent.FailureBadRequest:      CodeUpstream,
	runevent.FailureContextOverflow: CodeUpstream,
	runevent.FailureOutputTruncated: CodeIncomplete,
	runevent.FailureContentFiltered: CodeIncomplete,
	runevent.FailureBudgetExhausted: CodeInternal,
	runevent.FailureInterrupted:     CodeInternal,
	runevent.FailureInternal:        CodeInternal,
	"":                              CodeInternal,
}

// Terminal is the old terminal event of an outcome.
func Terminal(o domain.Outcome, thread, run string) runevent.Event {
	switch o.Status {
	case domain.Completed:
		return runevent.NewRunFinished(thread, run)
	case domain.Cancelled:
		return runevent.NewRunError(CodeCancelled, cancelledText)
	case domain.Interrupted:
		return runevent.NewRunError(CodeInternal, o.Reason)
	}
	code, ok := failureCodes[o.FailureKind]
	if !ok {
		code = o.FailureKind
	}
	return runevent.NewRunError(code, o.Reason)
}
