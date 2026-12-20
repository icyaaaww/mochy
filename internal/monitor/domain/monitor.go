// Package domain holds the Monitor rules: the aggregate, its identity,
// admission and limits, the cadence of its ticks, the verdict of a check
// command and what one tick commits. It is pure: callers pass the time.
package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// ID is "m" followed by 32 lowercase hex digits.
type ID string

// NewID derives the id from the tool call that creates the monitor, so a
// replay of the same call names the same monitor.
func NewID(exec kernel.ExecID) ID {
	sum := sha256.Sum256([]byte("monitor:" + string(exec)))
	return ID("m" + hex.EncodeToString(sum[:16]))
}

// WorkKey is the key of the monitor's one work item, of the kind its
// source runs on.
func WorkKey(id ID) string { return "monitor:" + string(id) }

// The work kinds of monitors: one live item per active monitor, keyed
// WorkKey, its payload the monitor's id. KindFire runs a clock monitor's
// ticks, due at its next_at; KindStream follows a stream monitor's
// command.
const (
	KindFire   workdomain.KindName = "monitor.fire"
	KindStream workdomain.KindName = "monitor.stream"
)

// Source is what makes a monitor fire.
type Source string

const (
	// SourceClock fires on a time: an interval, at or a cron rule.
	SourceClock Source = "clock"
	// SourceStream fires on the lines its long-running command prints.
	SourceStream Source = "stream"
)

// Source is m's source, derived from its row: a monitor without a time is
// a stream. It is the one rule that picks a monitor's work kind; Stop, the
// worker and the views all ask it.
func (m Monitor) Source() Source {
	if m.At.IsZero() && m.Interval == 0 && m.Cron == "" {
		return SourceStream
	}
	return SourceClock
}

// WorkKind is the work kind of s's monitors.
func (s Source) WorkKind() workdomain.KindName {
	if s == SourceStream {
		return KindStream
	}
	return KindFire
}

// StreamKey is the StartKey of a stream monitor's command: one process
// for the monitor's whole life, whoever holds its item.
func StreamKey(id ID) execenv.StartKey { return execenv.StartKey("monitor:" + string(id) + ":stream") }

// StreamNoticeKey is the inbox idempotency key of the stream delivery
// that committed m: "o" and its cursor while m is active, "end" once m
// ended. Every delivery moves the cursor past what it carries, by a CAS
// from where it was, and a monitor ends once, so no two deliveries share
// a key; the last one of an active stream is found by its cursor alone,
// whichever attempt sent it. The letters keep it apart from TickKey's
// digits.
func (m Monitor) StreamNoticeKey() string {
	if !m.Active() {
		return "monitor:" + string(m.ID) + ":end"
	}
	return "monitor:" + string(m.ID) + ":o" + strconv.FormatInt(m.StreamOffset, 10)
}

// TickKey names one tick: the check command's StartKey and the inbox
// idempotency key. Every retry or takeover of the tick due at at shares it.
func TickKey(id ID, at time.Time) string {
	return "monitor:" + string(id) + ":" + strconv.FormatInt(at.UnixMilli(), 10)
}

// EndReason says why a monitor ended; empty while it is active.
type EndReason string

const (
	EndDone            EndReason = "done"
	EndExpired         EndReason = "expired"
	EndCancelled       EndReason = "cancelled"
	EndCheckFailing    EndReason = "check_failing"
	EndEnvironmentGone EndReason = "environment_gone"
	EndBranchDeleted   EndReason = "branch_deleted"
	EndFailed          EndReason = "failed"
	// EndExited: a stream's command exited, or its process was lost.
	EndExited EndReason = "exited"
)

// StatusActive is the status of a monitor that has not ended.
const StatusActive = "active"

// Monitor is one row of the monitors table. Its times are UTC
// milliseconds; a zero time is an unset column. A clock monitor sets
// exactly one of At, Interval and Cron; Anchor is set with Interval, Zone
// with Cron. A stream monitor sets none of them, nor NextAt, and
// ExpiresAt only when it was given one. Command, World, Machine and
// WorldKey are empty for a monitor without a command.
type Monitor struct {
	ID         ID
	Owner      kernel.OwnerID
	Branch     kernel.BranchID
	Tree       kernel.TreeID
	RootBranch kernel.BranchID
	RootTree   kernel.TreeID
	CreateExec kernel.ExecID

	Description string
	Prompt      string

	At        time.Time
	Interval  time.Duration
	Anchor    time.Time
	Recurring bool
	ExpiresAt time.Time

	// Cron is a wall-clock rule (ParseCron) and Zone the time zone it runs
	// in, kept from the monitor's creation by its IANA name.
	Cron string
	Zone *time.Location
	// ZoneUnloaded is the stored name of a zone this server does not load,
	// Zone being nil then; the monitor is Unreadable.
	ZoneUnloaded string
	// ZoneDefaulted: Admit ran the rule in UTC for want of any other zone.
	// It is not stored, so only the receipt of the creating call says so.
	ZoneDefaulted bool

	Command  string
	World    execenv.Ref
	Machine  kernel.MachineID
	WorldKey execenv.WorldKey
	// WorldID pins a sandbox monitor to environment_worlds.id.
	WorldID string
	// ContainerHandle records the container handle incarnation observed when a
	// stream monitor started so resume detects recreated containers before Start.
	ContainerHandle string

	EndReason EndReason
	EndedAt   time.Time
	// Closed: the monitor's item has ended after it, and its processes
	// were let go; Insert writes it false, and only MarkClosed sets it.
	Closed bool

	// NextAt is when the next tick is due, and that tick's identity.
	NextAt time.Time
	// LastTickAt is the last committed tick that started the command: the
	// process record still to be released.
	LastTickAt    time.Time
	Fires         int
	CheckErrors   int
	LastEventHash string
	LastCheckedAt time.Time
	LastFiredAt   time.Time
	LastError     string
	CreatedAt     time.Time
	// StreamOffset is a stream's cursor: the bytes of its command's output
	// before it were delivered, or skipped by a delivery. It moves only in
	// a committed delivery.
	StreamOffset int64
}

// Active reports whether the monitor has not ended.
func (m Monitor) Active() bool { return m.EndReason == "" }

// Once reports whether the monitor fires at one time (At) rather than on an
// interval.
func (m Monitor) Once() bool { return !m.At.IsZero() }

// HasCommand reports whether a check command gates the monitor's notices.
func (m Monitor) HasCommand() bool { return m.Command != "" }

// ReleaseAt is when an ended monitor leaves the list, and a stream's
// output is let go: ListEndedWithin after its end.
func (m Monitor) ReleaseAt() time.Time { return m.EndedAt.Add(ListEndedWithin) }

// Status is what tools and the panel show: active, or the end reason.
func (m Monitor) Status() string {
	if m.Active() {
		return StatusActive
	}
	return string(m.EndReason)
}

// Reach is whose monitors a caller may see and stop: the owner's, through
// the branch's own tree (the agent's tools) or, with Root, through the
// user's conversation the tree belongs to (the panel).
type Reach struct {
	Owner kernel.OwnerID
	Tree  kernel.TreeID
	Root  bool
}

// ms is t as the store keeps a monitor's times: UTC, whole milliseconds,
// so a value read back equals the one written and a tick's key is exact.
func ms(t time.Time) time.Time { return t.UTC().Truncate(time.Millisecond) }
