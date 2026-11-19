package domain

import (
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// RunOutcome is how a run ended.
type RunOutcome string

const (
	OutcomeCompleted   RunOutcome = "completed"
	OutcomeFailed      RunOutcome = "failed"
	OutcomeCancelled   RunOutcome = "cancelled"
	OutcomeInterrupted RunOutcome = "interrupted"
)

// RunStatus is the status a list shows for a run (old biz.RunStatus).
type RunStatus string

const (
	RunRunning     RunStatus = "running"
	RunSucceeded   RunStatus = "succeeded"
	RunFailed      RunStatus = "failed"
	RunCancelled   RunStatus = "cancelled"
	RunInterrupted RunStatus = "interrupted"
)

func statusOf(o RunOutcome) RunStatus {
	switch o {
	case OutcomeCompleted:
		return RunSucceeded
	case OutcomeCancelled:
		return RunCancelled
	case OutcomeInterrupted:
		return RunInterrupted
	}
	return RunFailed
}

// MaxRunRecords bounds the runs an Entry remembers, newest kept. Unread
// stays exact past it; only UnreadRuns lists no older run.
const MaxRunRecords = 16

// RunRecord is one run of the branch. EndedNo is the branch's count of
// ended runs once this one ended (0 while it runs): the per-branch order a
// read mark compares against, so every ended run, even one that wrote
// nothing, is a step past the previous one. Stop is how a failed run
// stopped on its channels (old conversation_runs.stop). FinalNo is the
// branch's last own visible user or assistant message when it ended (old
// final_message_id): a tool result or injection the run ended on is not
// one. It is 0 while the run runs and when the branch has none of its own.
type RunRecord struct {
	Run       kernel.RunID
	ClientRun string
	Status    RunStatus
	StartedAt time.Time
	EndedNo   kernel.Seq
	Stop      *wire.RunStop
	FinalNo   int64
}

func startRun(rs []RunRecord, f RunStarted) []RunRecord {
	rs = append(slices.Clone(rs), RunRecord{Run: f.Run, ClientRun: f.ClientRun, Status: RunRunning, StartedAt: f.At.UTC()})
	if n := len(rs); n > MaxRunRecords {
		rs = rs[n-MaxRunRecords:]
	}
	return rs
}

func endRun(rs []RunRecord, f RunEnded, endedNo kernel.Seq, final int64) []RunRecord {
	i := slices.IndexFunc(rs, func(r RunRecord) bool { return r.Run == f.Run })
	if i < 0 {
		return rs
	}
	rs = slices.Clone(rs)
	if f.FinalNo != 0 {
		final = f.FinalNo
	}
	rs[i].Status, rs[i].EndedNo, rs[i].FinalNo = statusOf(f.Outcome), endedNo, final
	if rs[i].Status == RunFailed {
		rs[i].Stop = f.Stop
	}
	return rs
}

// RunView is a run as a list shows it.
type RunView struct {
	Run       kernel.RunID
	ClientRun string
	Status    RunStatus
	Stop      *wire.RunStop
	FinalNo   int64
}

func viewOf(r RunRecord) RunView {
	return RunView{Run: r.Run, ClientRun: r.ClientRun, Status: r.Status, Stop: r.Stop, FinalNo: r.FinalNo}
}

// LatestRun is the branch's last run however long ago, nil when it never
// ran (old latest_run).
func LatestRun(e Entry) *RunView {
	if len(e.Runs) == 0 {
		return nil
	}
	v := viewOf(e.Runs[len(e.Runs)-1])
	return &v
}

// ActiveRun is the running run, nil when none is.
func ActiveRun(e Entry) *RunView {
	for _, r := range slices.Backward(e.Runs) {
		if r.Run == e.ActiveRunID {
			v := viewOf(r)
			return &v
		}
	}
	return nil
}

// UnreadRuns are the remembered runs that ended past the read mark, oldest
// first; never nil.
func UnreadRuns(e Entry, rc ReadReceipt) []RunView {
	out := []RunView{}
	for _, r := range e.Runs {
		if r.EndedNo > rc.readSeq {
			out = append(out, viewOf(r))
		}
	}
	return out
}

// AckUpTo is the read mark acknowledging the named ended runs, named by
// Run or by the ClientRun a client shows: the largest EndedNo among them,
// 0 when none is a remembered ended run.
func AckUpTo(e Entry, runs []kernel.RunID) kernel.Seq {
	var upTo kernel.Seq
	for _, r := range e.Runs {
		named := slices.Contains(runs, r.Run) || (r.ClientRun != "" && slices.Contains(runs, kernel.RunID(r.ClientRun)))
		if r.EndedNo > 0 && named {
			upTo = max(upTo, r.EndedNo)
		}
	}
	return upTo
}
