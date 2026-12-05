package domain

import "time"

// The limits of monitors.
const (
	// MinIntervalWithCommand bounds how often a check command runs.
	MinIntervalWithCommand = time.Minute
	// MinIntervalNoCommandRecurring bounds the cost of a monitor that
	// delivers on every tick.
	MinIntervalNoCommandRecurring = 10 * time.Minute
	// MinIntervalNoCommandOnce is the shortest delayed one-time reminder.
	MinIntervalNoCommandOnce = time.Minute
	// MaxAhead is how far in the future at may be.
	MaxAhead = 30 * 24 * time.Hour
	// DefaultExpiry is the lifetime of a monitor that names none.
	DefaultExpiry = 7 * 24 * time.Hour
	// MaxExpiry is the longest lifetime a monitor may ask for.
	MaxExpiry = 30 * 24 * time.Hour
	// MaxActivePerConversation counts the active monitors of one user
	// conversation (root tree), sub-agents' included.
	MaxActivePerConversation = 20
	// MaxCommandBytes and MaxPromptBytes bound the texts a monitor keeps.
	MaxCommandBytes = 16 << 10
	MaxPromptBytes  = 16 << 10
	// MaxDescriptionRunes is the length of a label every notice and the
	// panel show.
	MaxDescriptionRunes = 80
	// MaxConsecutiveErrors ends a monitor whose check keeps failing.
	MaxConsecutiveErrors = 5
	// OnceRetry is when a one-time monitor checks again after an error or
	// an offline machine.
	OnceRetry = time.Minute
	// CheckTimeout is how long one check may run before it is killed.
	CheckTimeout = 60 * time.Second
	// MaxOutputBytes is how much output one check may print. It is a read
	// cap exec_command does not have: an unattended check repeats every
	// tick, so its network and hashing are bounded.
	MaxOutputBytes = 1 << 20
	// TailBytes is the end of the output a notice carries.
	TailBytes = 16 << 10
	// KillGrace is the time between the stop signal and the kill.
	KillGrace = 2 * time.Second
	// ListEndedWithin and ListEndedMax bound the ended monitors a list
	// shows beside the active ones, newest first. ListEndedWithin is also
	// how long an ended monitor's row is kept: monitor.purge deletes it
	// after, when nothing reads it any more.
	ListEndedWithin = 24 * time.Hour
	ListEndedMax    = 20
)
