package domain

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tool"
)

// YieldDue reports whether a running call with traits t should go to the
// background. The caller measures elapsed with its kernel.Clock.
func YieldDue(t tool.Traits, elapsed, yieldAfter time.Duration, yieldNow bool) bool {
	if t.Yieldable != tool.Yes {
		return false
	}
	return yieldNow || yieldAfter > 0 && elapsed >= yieldAfter
}

// AwaitHandle is what a background Deferred's Handle encodes: enough to
// reopen the World and keep reading the same process from any process,
// or start it there. A Local handle names a call that runs in the memory
// of the process that moved it (WebFetch, WebSearch): it has no World,
// and only that process can await it.
type AwaitHandle struct {
	Tool      string `json:"tool"`
	Provider  string `json:"provider,omitempty"`
	RefHandle string `json:"ref,omitempty"`
	StartKey  string `json:"start_key,omitempty"`
	Local     bool   `json:"local,omitempty"`
	// Args are the call's arguments, which its continuation and a read of
	// the session (write_stdin) read again.
	Args string `json:"args,omitempty"`
}

// handleVersion guards the encoding; a different version is ErrBadHandle.
const handleVersion = 1

type handleWire struct {
	V int `json:"v"`
	AwaitHandle
}

// EncodeHandle is the only encoding of a background handle.
func EncodeHandle(h AwaitHandle) []byte {
	b, _ := json.Marshal(handleWire{V: handleVersion, AwaitHandle: h}) // strings only
	return b
}

// DecodeHandle reverses EncodeHandle.
func DecodeHandle(b []byte) (AwaitHandle, error) {
	var w handleWire
	if err := json.Unmarshal(b, &w); err != nil {
		return AwaitHandle{}, fmt.Errorf("%w: %v", ErrBadHandle, err)
	}
	if w.V != handleVersion || w.Tool == "" || !w.Local && (w.Provider == "" || w.StartKey == "") {
		return AwaitHandle{}, ErrBadHandle
	}
	return w.AwaitHandle, nil
}

// BgEntry is how a call went to the background, which its receipt says.
type BgEntry int

const (
	// Started: the call asked for the background (run_in_background).
	Started BgEntry = iota
	// Moved: the user's send-now moved it.
	Moved
	// AutoMoved: it ran past AutoBackgroundAfter.
	AutoMoved
)

// AutoBackgroundAfter is how long a foreground call that can go to the
// background runs before it moves there on its own.
const AutoBackgroundAfter = 2 * time.Minute

// TaskGuidance closes the description of every tool that can go to the
// background (old toolmeta.BackgroundTaskGuidance).
const TaskGuidance = "A task receipt means running, not success. Continue independent work, or end your turn when " +
	"nothing else can be done; completion notifications will resume the conversation. " +
	"Prefer those notifications over polling. Use " + ToolTaskStop + " to cancel."

// AutoBackgroundNote ends the description of a tool whose slow calls go
// to the background on their own (old tools/background.go Info).
var AutoBackgroundNote = fmt.Sprintf("\n\nLong-running calls move to the background after %g minutes. ",
	AutoBackgroundAfter.Minutes()) + TaskGuidance

// receiptTail follows every receipt; it names the one tool that stops a
// task, never one that takes input, which not every task does.
const receiptTail = " You will be notified when it completes. Use " + ToolTaskStop + " to cancel."

// Receipt is the text the model gets in place of the result of a call that
// went to the background as task id, a tool call or a delegation alike;
// after is the foreground window an AutoMoved one ran past. The three
// texts are the old ones word for word: models read them across turns.
func Receipt(how BgEntry, id kernel.ExecID, after time.Duration) string {
	switch how {
	case Moved:
		return fmt.Sprintf("Task was moved to the background (ID: %s).", id) + receiptTail
	case AutoMoved:
		return fmt.Sprintf("Task was moved to the background after running for over %g minutes (ID: %s).",
			after.Minutes(), id) + receiptTail
	}
	return fmt.Sprintf("Task started in background with ID: %s.", id) + receiptTail
}

// BackgroundDeferred builds the background Deferred of exec at pos and its
// receipt.
func BackgroundDeferred(exec kernel.ExecID, pos tool.Pos, h AwaitHandle, how BgEntry) (tool.Deferred, string) {
	d := tool.Deferred{Kind: tool.DeferBackground, Exec: exec, Pos: pos, Handle: EncodeHandle(h)}
	return d, Receipt(how, exec, AutoBackgroundAfter)
}

// RunInBackground is the argument a call that can start in the background
// asks for it with.
const RunInBackground = "run_in_background"

// AsksBackground reports whether a call's args ask to start in the
// background; args that do not decode ask for nothing.
func AsksBackground(args string) bool {
	var a map[string]json.RawMessage
	if json.Unmarshal([]byte(args), &a) != nil {
		return false
	}
	var on bool
	return json.Unmarshal(a[RunInBackground], &on) == nil && on
}

// ToolTaskStop is the name of the tool that stops a background task.
const ToolTaskStop = "TaskStop"
