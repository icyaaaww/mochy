package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

func (q Question) ID() QuestionID              { return q.id }
func (q Question) Owner() kernel.OwnerID       { return q.spec.Owner }
func (q Question) Branch() kernel.BranchID     { return q.spec.Branch }
func (q Question) RootBranch() kernel.BranchID { return q.spec.RootBranch }
func (q Question) Run() kernel.RunID           { return q.spec.Run }
func (q Question) RootRun() kernel.RunID       { return q.spec.RootRun }
func (q Question) ToolCallID() string          { return q.spec.ToolCallID }
func (q Question) Kind() QuestionKind          { return q.spec.Intent.Kind }
func (q Question) Intent() AskIntent           { return q.spec.Intent }
func (q Question) Policy() AwayPolicy          { return q.spec.Policy }
func (q Question) AskedAt() time.Time          { return q.askedAt }
func (q Question) WireCall() string            { return q.spec.WireCall }
func (q Question) AwayFrom() time.Time         { return q.awayFrom }
func (q Question) Engaged() bool               { return q.engaged }

// Subject is the approval Target (a MachineID string), empty for a
// structured question (D-inbox-26).
func (q Question) Subject() string {
	if q.spec.Intent.Subject == nil {
		return ""
	}
	return q.spec.Intent.Subject.Target
}

func (q Question) Snapshot() QuestionSnapshot {
	return QuestionSnapshot{ID: q.id, Spec: q.spec, AskedAt: q.askedAt, AwayFrom: q.awayFrom, Engaged: q.engaged}
}

func (q Question) Asked() QuestionAsked {
	return QuestionAsked{Question: q.id, Owner: q.Owner(), Branch: q.Branch(), RootBranch: q.RootBranch(),
		Run: q.Run(), RootRun: q.RootRun(), Kind: q.Kind(), Subject: q.Subject()}
}

// AnswerOf is the Outcome a answers q with, its free text trimmed, or
// ErrInvalidAnswer when it does not fit q's Kind and Prompts.
func AnswerOf(q Question, a Answer) (Outcome, error) {
	a = a.normalized()
	if err := ValidateAnswer(q, a); err != nil {
		return Outcome{}, err
	}
	return Answered(a), nil
}

// Window is how long the user may be away before the question times out:
// the policy's away timeout, or its engaged window once the user has
// started answering.
func (q Question) Window() time.Duration {
	if q.engaged {
		return max(q.spec.Policy.Engaged(), q.spec.Policy.AwayTimeout)
	}
	return q.spec.Policy.AwayTimeout
}

// Deadline is when the question times out given presence p: Window after
// the later of AwayFrom and the end of the last watching lease.
func (q Question) Deadline(p Presence) time.Time {
	start := q.awayFrom
	if u := p.WatchedUntil(); u.After(start) {
		start = u
	}
	return start.Add(q.Window())
}

// Due reports whether the pending question times out at now under p; an
// approval times out as a denial (D-inbox-5).
func (q Question) Due(now time.Time, p Presence) bool { return !now.Before(q.Deadline(p)) }

// Countdown is the window a client shows a countdown for at now on the
// pending question, or false when none is shown: while someone watches or
// the user has started answering.
func (q Question) Countdown(p Presence, now time.Time) (time.Time, time.Duration, bool) {
	if q.engaged || p.WatchedAt(now) {
		return time.Time{}, 0, false
	}
	return q.Deadline(p), q.Window(), true
}

// Engage records that the user started answering the pending question; it
// is sticky. changed is false when it already was.
func (q *Question) Engage() bool {
	if q.engaged {
		return false
	}
	q.engaged = true
	return true
}

// RestartAwayClock starts the pending question's away clock at now when a
// process loads it, so time nobody could observe is not counted.
func (q *Question) RestartAwayClock(now time.Time) bool {
	now = now.UTC()
	if !now.After(q.awayFrom) {
		return false
	}
	q.awayFrom = now
	return true
}

// PresenceKey is the key of the presence that watches q.
func (q Question) PresenceKey() PresenceKey {
	return PresenceKey{Owner: q.Owner(), RootRun: q.RootRun()}
}
