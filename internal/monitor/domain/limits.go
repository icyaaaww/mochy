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

// The limits of stream monitors.
const (
	// StreamKeep is how much of a stream's output its world keeps: older
	// output is rotated away.
	StreamKeep = 64 << 20
	// StreamPoll is how often the stream's last notice is asked about while
	// lines wait behind it: the first line holds the ones after it that
	// long at least.
	StreamPoll = 200 * time.Millisecond
	// BucketLines and BucketRefill are the line budget: a burst of 200
	// lines, about 100 a minute after it.
	BucketLines  = 200
	BucketRefill = 100
	// MaxLineRunes and MaxNoticeRunes bound a line and a notice's lines;
	// 200 lines of 160 characters fit one notice.
	MaxLineRunes   = 1000
	MaxNoticeRunes = 32000
	// StreamRecheck is how often a following attempt reads its row and
	// whether its branch was deleted.
	StreamRecheck = time.Minute
	// StreamAttempt is how long one attempt follows the stream before it
	// ends and the item is claimed again, so its failures count from zero.
	StreamAttempt = time.Hour
	// MaxOutputRead and DefaultOutputRead bound one MonitorOutput read.
	MaxOutputRead     = 64 << 10
	DefaultOutputRead = 16 << 10
	// OutputWait is how long a MonitorOutput read waits at the end of the
	// output before it answers with what there is.
	OutputWait = time.Second
)
