package domain

type OutcomeKind uint8

const (
	OutcomeCompleted OutcomeKind = iota + 1
	OutcomeFailed
	OutcomeCancelled
	OutcomeTimedOut
	// OutcomeLost: dispatched, then the holder went offline or was revoked,
	// so the op may have run (D-machine-9).
	OutcomeLost
)

type FailureKind uint8

const (
	// FailureOp: the daemon ran the op and it failed.
	FailureOp FailureKind = iota + 1
	// FailureTruncated: the body hit its size limit.
	FailureTruncated
	// FailureOffline and FailureRevoked: never dispatched.
	FailureOffline
	FailureRevoked
)

type CancelReason uint8

const (
	CancelRequested CancelReason = iota + 1
	CancelCallerLost
)

// Outcome is how a call ended.
type Outcome struct {
	Kind    OutcomeKind
	Failure FailureKind
	Cancel  CancelReason
	// Detail is the daemon's error text for FailureOp.
	Detail string
}

func Completed() Outcome               { return Outcome{Kind: OutcomeCompleted} }
func Failed(k FailureKind) Outcome     { return Outcome{Kind: OutcomeFailed, Failure: k} }
func Cancelled(r CancelReason) Outcome { return Outcome{Kind: OutcomeCancelled, Cancel: r} }
func TimedOut() Outcome                { return Outcome{Kind: OutcomeTimedOut} }
func Lost() Outcome                    { return Outcome{Kind: OutcomeLost} }
func OpFailed(detail string) Outcome {
	return Outcome{Kind: OutcomeFailed, Failure: FailureOp, Detail: detail}
}

// reportable reports whether a daemon may report o; Lost, CallerLost and the
// never-dispatched failures are decided by the server only.
func (o Outcome) reportable() bool {
	switch o.Kind {
	case OutcomeCompleted, OutcomeTimedOut:
		return true
	case OutcomeFailed:
		return o.Failure == FailureOp || o.Failure == FailureTruncated
	case OutcomeCancelled:
		return o.Cancel == CancelRequested
	}
	return false
}
