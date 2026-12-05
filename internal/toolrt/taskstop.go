package toolrt

import (
	"context"
	"errors"
)

// ErrTaskNotFound is a TaskStopper's answer for an id that names no task the
// scope may stop: another owner's, another tree's, or none at all. TaskStop
// answers it in the words of a missing background task, so the caller never
// learns which of those it was.
var ErrTaskNotFound = errors.New("toolrt: task not found")

// TaskStopper stops a task owned by a context above tools, which TaskStop
// reaches by the form of its id (IsMonitorTaskID). sc is the TaskStop call's
// trusted scope: only tasks of sc.Owner in sc.Tree may be stopped. text is
// the tool result as is, a JSON object {"id","tool","status"}. Stopping
// again is safe and answers the state found: "cancelled" for a task this or
// an earlier stop ended, the real end reason for one that ended otherwise.
type TaskStopper interface {
	StopTask(ctx context.Context, sc Scope, id string) (text string, err error)
}

// monitorIDLen is "m" and 32 hex digits. A machine id is "m" and 24, so the
// two never share a form.
const monitorIDLen = 33

// IsMonitorTaskID reports whether id has a Monitor's form: "m" and 32
// lowercase hex digits.
func IsMonitorTaskID(id string) bool {
	if len(id) != monitorIDLen || id[0] != 'm' {
		return false
	}
	for i := 1; i < len(id); i++ {
		if c := id[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
