package domain

import "errors"

// ErrStopped is the one stop cause: an attempt's ctx is cancelled
// with Stopped(reason), and tools and the loop tell a stop apart from any
// other end with errors.Is(cause, ErrStopped).
var ErrStopped = errors.New("stopped")

// StopReason says why an execution was stopped.
type StopReason string

const (
	StopUser StopReason = "user"
	// StopModel: the model stopped a background call with TaskStop.
	StopModel      StopReason = "model"
	StopDeleted    StopReason = "deleted"
	StopParent     StopReason = "parent"
	StopSuperseded StopReason = "superseded"
)

// Stopped is the stop cause for reason; it is ErrStopped.
func Stopped(reason StopReason) error { return stopped{reason} }

// StopReasonOf is the reason of the stop cause err carries, "" when err is
// not one: what an end that read no stop record knows of its stop.
func StopReasonOf(err error) StopReason {
	var s stopped
	if errors.As(err, &s) {
		return s.reason
	}
	return ""
}

type stopped struct{ reason StopReason }

func (s stopped) Error() string        { return "stopped (" + string(s.reason) + ")" }
func (s stopped) Is(target error) bool { return target == ErrStopped }
