package app

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/kernel"
)

// Work kind names of the items run's own Txs enqueue; run/worker registers
// them.
const (
	KindAttempt = "run.attempt"
	KindWake    = "run.wake"
)

// ErrBadPayload: an item payload that does not decode; retrying cannot help.
var ErrBadPayload = errors.New("run: malformed payload")

// AttemptPayload is the payload of a run.attempt item. Branch is there for
// the item's fence key, kernel.WriterKey(Branch); Owner for the attempt's
// StopWatch entry, empty in an item enqueued before it was added, which
// only a recorded stop then reaches.
type AttemptPayload struct {
	Run         kernel.RunID    `json:"run"`
	Exec        kernel.ExecID   `json:"exec"`
	Branch      kernel.BranchID `json:"branch"`
	Owner       kernel.OwnerID  `json:"owner,omitempty"`
	TraceParent string          `json:"traceparent,omitempty"`
}

func EncodeAttempt(p AttemptPayload) ([]byte, error) {
	if p.Run == "" || p.Exec == "" || p.Branch == "" {
		return nil, fmt.Errorf("%w: attempt %+v", ErrBadPayload, p)
	}
	return json.Marshal(p)
}

func DecodeAttempt(b []byte) (AttemptPayload, error) {
	var p AttemptPayload
	if err := json.Unmarshal(b, &p); err != nil {
		return p, fmt.Errorf("%w: %w", ErrBadPayload, err)
	}
	if p.Run == "" || p.Exec == "" || p.Branch == "" {
		return p, fmt.Errorf("%w: attempt %s", ErrBadPayload, b)
	}
	return p, nil
}

// AttemptFenceKey is the fence key of a run.attempt item; "" for a payload
// that does not decode, which work refuses to enqueue.
func AttemptFenceKey(payload []byte) string {
	p, err := DecodeAttempt(payload)
	if err != nil {
		return ""
	}
	return kernel.WriterKey(p.Branch)
}

// AttemptTraceParent extracts the W3C traceparent carried by a run.attempt
// payload, or "" if absent or undecodable.
func AttemptTraceParent(payload []byte) string {
	p, err := DecodeAttempt(payload)
	if err != nil {
		return ""
	}
	return p.TraceParent
}

// wakeJSON is the stored payload of a run.wake item.
type wakeJSON struct {
	Kind   WakeKind        `json:"kind"`
	Owner  kernel.OwnerID  `json:"owner,omitempty"`
	Branch kernel.BranchID `json:"branch,omitempty"`
}

// EncodeWake returns the payload of a run.wake item for j; its dedupe key
// is j.DedupeKey().
func EncodeWake(j WakeJob) ([]byte, error) {
	if err := checkWake(j); err != nil {
		return nil, err
	}
	return json.Marshal(wakeJSON(j))
}

func DecodeWake(b []byte) (WakeJob, error) {
	var w wakeJSON
	if err := json.Unmarshal(b, &w); err != nil {
		return WakeJob{}, fmt.Errorf("%w: %w", ErrBadPayload, err)
	}
	j := WakeJob(w)
	return j, checkWake(j)
}

// checkWake: a branch wake needs the owner and branch it admits on.
func checkWake(j WakeJob) error {
	if j.Kind == WakeBranch && j.Owner != "" && j.Branch != "" {
		return nil
	}
	return fmt.Errorf("%w: wake %+v", ErrBadPayload, j)
}
