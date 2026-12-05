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
)

// ID is "m" followed by 32 lowercase hex digits.
type ID string

// NewID derives the id from the tool call that creates the monitor, so a
// replay of the same call names the same monitor.
func NewID(exec kernel.ExecID) ID {
	sum := sha256.Sum256([]byte("monitor:" + string(exec)))
	return ID("m" + hex.EncodeToString(sum[:16]))
}

// WorkKey is the key of the monitor's one monitor.fire work item.
func WorkKey(id ID) string { return "monitor:" + string(id) }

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
)

// StatusActive is the status of a monitor that has not ended.
const StatusActive = "active"

// Monitor is one row of the monitors table. Its times are UTC
// milliseconds; a zero time is an unset column. Exactly one of At and
// Interval is set; Anchor is set with Interval. Command, World, Machine and
// WorldKey are empty for a monitor without a check command.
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

	Command  string
	World    execenv.Ref
	Machine  kernel.MachineID
	WorldKey execenv.WorldKey

	EndReason EndReason
	EndedAt   time.Time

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
}

// Active reports whether the monitor has not ended.
func (m Monitor) Active() bool { return m.EndReason == "" }

// Once reports whether the monitor fires at one time (At) rather than on an
// interval.
func (m Monitor) Once() bool { return !m.At.IsZero() }

// HasCommand reports whether a check command gates the monitor's notices.
func (m Monitor) HasCommand() bool { return m.Command != "" }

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
