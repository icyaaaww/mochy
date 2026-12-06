package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"time"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/execenv"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// Output accumulates one check's output as it is read: its size, the hash
// of its raw bytes, whether any byte is not ASCII whitespace, and its end.
// The zero value is empty and ready.
type Output struct {
	sum      hash.Hash
	n        int64
	nonBlank bool
	win      []byte
}

// tailWindow holds enough raw bytes that TailLines always cuts an
// overflowing output, aligning its start to a rune and then a line.
const tailWindow = TailBytes + utf8.UTFMax

// Add appends one chunk read from the output.
func (o *Output) Add(b []byte) {
	if o.sum == nil {
		o.sum = sha256.New()
	}
	o.sum.Write(b)
	o.n += int64(len(b))
	for _, c := range b {
		if !blank(c) {
			o.nonBlank = true
			break
		}
	}
	if len(b) >= tailWindow {
		o.win = append(o.win[:0], b[len(b)-tailWindow:]...)
		return
	}
	o.win = append(o.win, b...)
	if over := len(o.win) - tailWindow; over > 0 {
		o.win = append(o.win[:0], o.win[over:]...)
	}
}

// blank is ASCII whitespace, the set exec_command's "no output" trims
// short of Unicode spaces: it is judged byte by byte across chunks.
func blank(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\v' || c == '\f'
}

// Over reports more output than one check may print.
func (o *Output) Over() bool { return o != nil && o.n > MaxOutputBytes }

// Blank reports output that is empty once ASCII whitespace is removed.
func (o *Output) Blank() bool { return o == nil || !o.nonBlank }

// Hash is the hex sha256 of the raw output.
func (o *Output) Hash() string {
	if o == nil || o.sum == nil {
		sum := sha256.Sum256(nil)
		return hex.EncodeToString(sum[:])
	}
	return hex.EncodeToString(o.sum.Sum(nil))
}

// Tail is the last TailBytes of the output as a model reads it.
func (o *Output) Tail() string {
	if o == nil {
		return ""
	}
	return toolsdomain.Normalize([]byte(toolsdomain.TailLines(string(o.win), TailBytes)))
}

// Fault is a check that failed for a reason outside its exit status.
type Fault int

const (
	NoFault Fault = iota
	// StartFailed: Start returned an error that is neither offline nor a
	// gone world.
	StartFailed
	// Unreachable: the environment did not answer Start, retried once
	// under the same key, or its reads until the check's time ran out.
	Unreachable
	// ReadFailed: reading the output failed with neither offline nor an
	// unreachable environment.
	ReadFailed
)

// Check is what running a tick's check command established.
type Check struct {
	// Started: a Start was sent, so the tick's process record exists or
	// may exist and must be released.
	Started bool
	// Gone: the pinned world no longer exists.
	Gone bool
	// Offline: opening, starting, reading or killing met an offline
	// machine.
	Offline bool
	Fault   Fault
	// Detail is the provider's error text for StartFailed and ReadFailed.
	Detail string
	// TimedOut: the check ran past CheckTimeout and was killed.
	TimedOut bool
	// Exit is the sealed exit status, when the output was read to its end.
	Exit   *execenv.Exit
	Output *Output
}

// Verdict is what a tick concluded.
type Verdict int

const (
	// NoCommand: a monitor without a check command delivers every tick.
	NoCommand Verdict = iota
	// Quiet: the check printed nothing.
	Quiet
	// Repeat: the check printed exactly the last event's output.
	Repeat
	// Event: the check printed something new.
	Event
	// Failed: the check did not run to a usable conclusion.
	Failed
	// Offline: the check's machine is offline; it is not an error.
	Offline
	// Gone: the pinned world is unavailable for good.
	Gone
	// BranchDeleted: the target branch, or the user's conversation it
	// belongs to, was deleted.
	BranchDeleted
	// Unreadable: a cron monitor's stored rule or zone does not read on
	// this server (Monitor.Unreadable); it ends failed without a check.
	Unreadable
)

// Outcome is one tick's conclusion with what its commit records.
type Outcome struct {
	Verdict Verdict
	// Started: a Start was sent this tick (see Check.Started).
	Started bool
	// Hash, Exit and Output describe an Event.
	Hash   string
	Exit   *int
	Output string
	// Error is the server-written reason of Failed, Gone or Unreadable.
	Error string
}

// Classify is the check command contract: output is the event, empty
// output is nothing to report whatever the exit code, and a check that
// could not run or was killed is an error. Error texts never quote the
// output; they say whether the command or its environment is at fault.
func Classify(c Check, lastEventHash string) Outcome {
	o := Outcome{Started: c.Started}
	failed := func(format string, args ...any) Outcome {
		o.Verdict, o.Error = Failed, fmt.Sprintf(format, args...)
		return o
	}
	switch {
	case c.Gone:
		o.Verdict = Gone
		return o
	case c.Offline:
		o.Verdict = Offline
		return o
	case c.Fault == Unreachable:
		return failed("the environment could not be reached to run the check; the command itself may be fine")
	case c.Fault == StartFailed:
		return failed("the check could not be started: %s", c.Detail)
	case c.Fault == ReadFailed:
		return failed("the check's output could not be read: %s", c.Detail)
	case c.Output.Over():
		return failed("the check printed more than %d bytes; print only what should wake you", MaxOutputBytes)
	case c.TimedOut || c.Exit != nil && c.Exit.Signal != "":
		// One text for both: an attempt that takes over after the kill only
		// sees the signal, and concludes as the one that killed.
		return failed("the check was killed before it exited; a check is killed after %ds and must exit on its own each tick: no loop, sleep or --watch. To follow a command that keeps running, create a stream: the command alone, without interval_ms, at or cron", int(CheckTimeout/time.Second))
	case c.Exit == nil || c.Exit.Lost:
		return failed("the check's process was lost before it exited")
	case c.Exit.Aborted:
		return failed("the check was stopped before it started")
	case c.Exit.Code == 126 || c.Exit.Code == 127:
		return failed("the check could not run (exit code %d: the command was not found or is not executable)", c.Exit.Code)
	case c.Output.Blank():
		o.Verdict = Quiet
		return o
	}
	o.Hash = c.Output.Hash()
	if o.Hash == lastEventHash {
		o.Verdict, o.Hash = Repeat, ""
		return o
	}
	code := c.Exit.Code
	o.Verdict, o.Exit, o.Output = Event, &code, c.Output.Tail()
	return o
}
