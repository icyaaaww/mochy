package domain

import (
	"errors"
	"testing"
	"time"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	msgwire "github.com/mochyai/mochy/internal/msg/wire"
)

func stoppedRun(t *testing.T, o execdomain.Outcome) *Record {
	t.Helper()
	return ended(admitted(t), o)
}

func TestDecideSend(t *testing.T) {
	tests := []struct {
		name   string
		active *Record
		branch convdomain.BranchStatus
		want   SendDecision
		err    error
	}{
		{"idle", nil, convdomain.BranchStatus{}, SendAdmit, nil},
		{"busy", admitted(t), convdomain.BranchStatus{}, SendEnqueue, nil},
		{"deleted", nil, convdomain.BranchStatus{Deleted: true}, "", msgwire.ErrBranchDeleted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DecideSend(tt.active, tt.branch)
			if got != tt.want || !errors.Is(err, tt.err) {
				t.Fatalf("got %s, %v", got, err)
			}
		})
	}
}

// Port of internal/biz/continue_test.go TestCanContinue (chat rows 32,
// 37): only the branch tail decides, never how the last run ended.
func TestCanContinue(t *testing.T) {
	answered := convdomain.Tail{Role: msgwire.RoleAssistant}
	tests := []struct {
		name   string
		tail   convdomain.Tail
		active *Record
		err    error
	}{
		{"complete text answer", answered, nil, ErrNotContinuable},
		{"empty branch", convdomain.Tail{Empty: true}, nil, ErrNotContinuable},
		{"incomplete answer", convdomain.Tail{Role: msgwire.RoleAssistant, Incomplete: true}, nil, nil},
		{"tool call without result", convdomain.Tail{Role: msgwire.RoleAssistant, HasCalls: true}, nil, nil},
		{"tool result", convdomain.Tail{Role: msgwire.RoleTool}, nil, nil},
		{"user turn", convdomain.Tail{Role: msgwire.RoleUser}, nil, nil},
		{"ended run with a complete answer", answered, stoppedRun(t, Stopped()), ErrNotContinuable},
		{"completed run with a user tail", convdomain.Tail{Role: msgwire.RoleUser}, stoppedRun(t, Completed()), nil},
		{"busy", convdomain.Tail{Role: msgwire.RoleUser}, admitted(t), ErrSlotBusy},
		{"busy beats nothing to continue", answered, admitted(t), ErrSlotBusy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := CanContinue(tt.tail, tt.active); !errors.Is(err, tt.err) {
				t.Fatalf("err = %v, want %v", err, tt.err)
			}
		})
	}
}

// wakeRun is a wake run admitted at t0 and ended with o.
func wakeRun(t *testing.T, o execdomain.Outcome) *Record { t.Helper(); return wakeRunAt(t, t0, 0, o) }

// wakeRunFor is a wake run admitted for the pending items up to Seq
// wokenFor and ended with o.
func wakeRunFor(t *testing.T, wokenFor int64, o execdomain.Outcome) *Record {
	t.Helper()
	return wakeRunAt(t, t0, wokenFor, o)
}

func wakeRunAt(t *testing.T, at time.Time, wokenFor int64, o execdomain.Outcome) *Record {
	t.Helper()
	req := admitReq(KindWake)
	req.WokenFor = wokenFor
	r, err := Admit(req, place, nil, convdomain.BranchStatus{Tree: "t1"}, at)
	if err != nil {
		t.Fatal(err)
	}
	return ended(&r, o)
}

func TestDecideWake(t *testing.T) {
	failed := wakeRun(t, Failed("internal"))
	failedEarly := wakeRunFor(t, 3, Failed("internal"))
	last := stoppedRun(t, Completed())
	tests := []struct {
		name string
		s    WakeState
		want WakeDecision
	}{
		{"idle with items", WakeState{Last: last, Newest: 3}, WakeAdmit},
		{"ended active with items", WakeState{Active: last, Last: last, Newest: 3}, WakeAdmit},
		{"busy", WakeState{Active: admitted(t), Last: last, Newest: 3}, WakeAbsorb},
		{"nothing waiting", WakeState{Last: last}, WakeNone},
		{"busy and nothing waiting", WakeState{Active: admitted(t)}, WakeNone},
		{"failed wake run does not wake itself", WakeState{Active: failed, Last: failed, Newest: 3, LastClaimed: 3}, WakeNone},
		{"failed wake run, item queued after its claim", WakeState{Active: failed, Last: failed, Newest: 4, LastClaimed: 3}, WakeAdmit},
		{"wake run failed before claiming does not wake itself", WakeState{Last: failedEarly, Newest: 3}, WakeNone},
		{"wake run failed before claiming, item queued after its admission", WakeState{Last: failedEarly, Newest: 4}, WakeAdmit},
		{"budget-exhausted wake run", WakeState{Last: wakeRun(t, BudgetExhausted()), Newest: 2, LastClaimed: 2}, WakeNone},
		{"timed-out wake run", WakeState{Last: wakeRun(t, execdomain.TimedOutOutcome("t")), Newest: 2, LastClaimed: 2}, WakeNone},
		{"stopped wake run wakes", WakeState{Last: wakeRun(t, Stopped()), Newest: 2, LastClaimed: 2}, WakeAdmit},
		{"failed user run wakes", WakeState{Last: stoppedRun(t, Failed("internal")), Newest: 2, LastClaimed: 2}, WakeAdmit},
		{"never ran, no receipt config", WakeState{Newest: 1}, WakeNone},
		{"never ran, receipt config", WakeState{Newest: 1, HasConfig: true}, WakeAdmit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DecideWake(tt.s); got != tt.want {
				t.Fatalf("got %s, want %s", got, tt.want)
			}
		})
	}
}

// Clock skew: the failed-wake rule reads store order only, so a run
// admitted by a holder whose clock runs a second ahead still lets an item
// the store queued after its claim wake the branch, and does not let one it
// already claimed wake it again.
func TestDecideWakeIgnoresClockSkew(t *testing.T) {
	ahead := wakeRunAt(t, t0.Add(time.Second), 0, Failed("internal"))
	if got := DecideWake(WakeState{Last: ahead, Newest: 8, LastClaimed: 7}); got != WakeAdmit {
		t.Errorf("item after the claim: %s, want admit", got)
	}
	behind := wakeRunAt(t, t0.Add(-time.Second), 0, Failed("internal"))
	if got := DecideWake(WakeState{Last: behind, Newest: 7, LastClaimed: 7}); got != WakeNone {
		t.Errorf("item it claimed: %s, want none", got)
	}
}
