package stream

import (
	"github.com/mochyai/mochy/internal/agui"
	"github.com/mochyai/mochy/internal/execution/domain"
)

// Old RUN_ERROR codes of a run's end.
const (
	CodeCancelled  agui.FailureKind = "cancelled"
	CodeInternal   agui.FailureKind = "internal_error"
	CodeUpstream   agui.FailureKind = "upstream_error"
	CodeIncomplete agui.FailureKind = "output_incomplete"
)

// cancelledText is the old message of a user stop.
const cancelledText = "run was cancelled"

// failureCodes maps the native failure kinds the old client knows by another
// name; every other kind keeps its own (the business kinds) unless it is
// listed as internal.
var failureCodes = map[agui.FailureKind]agui.FailureKind{
	agui.FailureAuth:            CodeUpstream,
	agui.FailureRateLimited:     CodeUpstream,
	agui.FailureQuota:           CodeUpstream,
	agui.FailureUnavailable:     CodeUpstream,
	agui.FailureBadRequest:      CodeUpstream,
	agui.FailureContextOverflow: CodeUpstream,
	agui.FailureOutputTruncated: CodeIncomplete,
	agui.FailureContentFiltered: CodeIncomplete,
	agui.FailureBudgetExhausted: CodeInternal,
	agui.FailureInterrupted:     CodeInternal,
	agui.FailureInternal:        CodeInternal,
	"":                          CodeInternal,
}

// Terminal is the old terminal event of an outcome.
func Terminal(o domain.Outcome, thread, run string) agui.Event {
	switch o.Status {
	case domain.Completed:
		return agui.NewRunFinished(thread, run)
	case domain.Cancelled:
		return agui.NewRunError(CodeCancelled, cancelledText)
	case domain.Interrupted:
		return agui.NewRunError(CodeInternal, o.Reason)
	}
	code, ok := failureCodes[o.FailureKind]
	if !ok {
		code = o.FailureKind
	}
	return agui.NewRunError(code, o.Reason)
}
