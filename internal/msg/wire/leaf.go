package wire

import (
	"bytes"
	"encoding/json"

	"github.com/mochyai/mochy/internal/kernel"
)

// BranchTip is what the leaf rule reads about one live branch: where it
// forked (zero for a root), its own last node (zero when it has none yet)
// and whether a run is writing it. Delete and resolution callers pass
// only live branches.
type BranchTip struct {
	Branch  kernel.BranchID
	ForkAt  NodeRef
	Tail    NodeRef
	Running bool
}

// Own reports whether the branch has a node of its own.
func (t BranchTip) Own() bool { return t.Tail != NodeRef{} }

// GrowsFrom reports whether a live branch other than own grows from node
// n: one with a node of its own forked at n, or an empty one forked at n
// with a running run. It is the one rule entries, leaf resolution and
// deletion share (old branchGrowsFromSQL).
func GrowsFrom(tips []BranchTip, n NodeRef, own kernel.BranchID) bool {
	for _, t := range tips {
		if t.Branch == own || t.ForkAt != n {
			continue
		}
		if t.Own() || t.Running {
			return true
		}
	}
	return false
}

// IsLeaf reports whether tip is a leaf: no other live branch grows from its
// tail. A branch with no node of its own has no tail and is a leaf; its
// siblings at the same fork point do not continue it.
func IsLeaf(tips []BranchTip, tip BranchTip) bool {
	return !tip.Own() || !GrowsFrom(tips, tip.Tail, tip.Branch)
}

// IsNotice reports whether a node's Display marks it as a delivered
// notice (a task notification), which is shown but is not a user turn:
// system_reminder is true, or, as the old system wrote it, the reminder
// object itself.
func IsNotice(display json.RawMessage) bool {
	if len(display) == 0 || !bytes.Contains(display, []byte("system_reminder")) {
		return false
	}
	var d struct {
		SystemReminder json.RawMessage `json:"system_reminder"`
	}
	if json.Unmarshal(display, &d) != nil {
		return false
	}
	r := bytes.TrimSpace(d.SystemReminder)
	return bytes.Equal(r, []byte("true")) || len(r) > 0 && r[0] == '{'
}

// MonitorNoticeID returns the monitor_id recorded in display when it marks a
// delivered monitor notice, or "" otherwise.
func MonitorNoticeID(display json.RawMessage) string {
	if len(display) == 0 || !bytes.Contains(display, []byte(`"monitor"`)) {
		return ""
	}
	var d struct {
		SystemReminder struct {
			Type      string `json:"type"`
			MonitorID string `json:"monitor_id"`
		} `json:"system_reminder"`
	}
	if json.Unmarshal(display, &d) != nil || d.SystemReminder.Type != "monitor" {
		return ""
	}
	return d.SystemReminder.MonitorID
}
