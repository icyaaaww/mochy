// Package loop holds run's rules of one agent attempt (D-r4-17): the view folded from
// committed history, round sealing, the step at each boundary, dispatch
// classification, takeover and resume planning, and the attempt outcome. It
// imports neither eino nor inject; run/app/loop projects eino values into
// the shapes declared here.
package loop

import "errors"

var (
	// ErrRoundSealed: Seal was called on a round that is already sealed.
	ErrRoundSealed = errors.New("loop: round already sealed")
	// ErrIncompleteToolCall: a call that names no tool under a stop reason
	// other than length or filtered.
	ErrIncompleteToolCall = errors.New("loop: incomplete tool call")
	// ErrDeferredMismatch: a Deferred whose kind the tool does not declare.
	ErrDeferredMismatch = errors.New("loop: deferred kind does not match tool traits")
	// ErrMalformedHistory: a result for no open call, or a call left open
	// before a later non-result node.
	ErrMalformedHistory = errors.New("loop: malformed history")
	// ErrUnknownToolCall: an operation names a call that is not open.
	ErrUnknownToolCall = errors.New("loop: unknown tool call")
	// ErrClaimWithOpenCalls: inputs may only be claimed with no open call.
	ErrClaimWithOpenCalls = errors.New("loop: claim with open calls")
	// ErrMissingToolSnapshot: a ToolRef in the active epoch or delta has no
	// matching ToolSnapshot in the CAS map supplied to CompileContext.
	ErrMissingToolSnapshot = errors.New("loop: missing tool snapshot")
)
