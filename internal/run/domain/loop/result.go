package loop

// Result texts the model reads when a call did not end with its own output.
const (
	TextInterrupted = "The tool call was interrupted before it finished and was not retried. Check its effects before calling it again."
	TextCancelled   = "The user stopped the run before this tool call finished."
	TextDenied      = "The user did not approve this tool call, so it was not run."
	TextUnanswered  = "The user did not answer. Decide how to proceed on your own."
	// TextQuestionStopped is a question the user's stop closed before it
	// was answered.
	TextQuestionStopped = "No answer: the user stopped the run before answering these questions."
	// TextToolDisabled is the error result when the model calls a tool that
	// remains declared in the active epoch for prefix stability but is
	// disabled or unavailable in the current turn.
	TextToolDisabled = "This tool is currently disabled or unavailable and cannot be used."
	// TextEnvSwitchPending is the error result for subsequent world-dependent
	// calls in the same turn when an earlier use_environment call parks for
	// user approval.
	TextEnvSwitchPending = "The environment switch is awaiting user approval; retry after it is approved."
)

// ResultOf is the text and error flag of the result an action writes, or
// false for an action that writes no result itself (a dispatch outcome
// carries its own content, a parked call none).
func ResultOf(a Action) (text string, isError bool, ok bool) {
	switch a.Kind {
	case ActInterrupted:
		return TextInterrupted, true, true
	case ActCancelled:
		return TextCancelled, true, true
	case ActDenied:
		if a.Settle.Payload != "" {
			return a.Settle.Payload, true, true
		}
		return TextDenied, true, true
	case ActSettled:
		if a.Settle.Payload == "" && (a.Settle.Kind == SettleTimeout || a.Settle.Kind == SettleCancelled) {
			return TextUnanswered, false, true
		}
		return a.Settle.Payload, a.Settle.IsError, true
	}
	return "", false, false
}
