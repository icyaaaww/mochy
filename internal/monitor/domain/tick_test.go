package domain_test

import (
	"reflect"
	"testing"
	"time"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/monitor/domain"
)

func admit(t *testing.T, r domain.Request) domain.Monitor {
	t.Helper()
	m, err := domain.Admit(r, origin, t0)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func withCommand(r domain.Request) domain.Request {
	r.Command = str("gh run list | grep fail")
	return r
}

func once(at time.Duration) domain.Request {
	return domain.Request{Description: "remind", Prompt: "check the deploy", At: str(t0.Add(at).Format(time.RFC3339))}
}

// Check results a tick may read.
var (
	quiet     = domain.Check{Started: true, Exit: exited(0), Output: output("\n")}
	timedOut  = domain.Check{Started: true, TimedOut: true}
	offline   = domain.Check{Started: true, Offline: true}
	gone      = domain.Check{Started: true, Gone: true}
	printed   = func(s string) domain.Check { return domain.Check{Started: true, Exit: exited(1), Output: output(s)} }
	noCommand = domain.Outcome{Verdict: domain.NoCommand}
)

// tick runs the due tick of m a second late with c's verdict.
func tick(m domain.Monitor, c domain.Check) domain.Step {
	return m.Advance(domain.Classify(c, m.LastEventHash), m.NextAt.Add(time.Second))
}

// notices runs the checks in order and counts the notices delivered.
func notices(t *testing.T, m domain.Monitor, checks ...domain.Check) (domain.Monitor, int) {
	t.Helper()
	n := 0
	for i, c := range checks {
		s := tick(m, c)
		if !s.Row.Active() {
			t.Fatalf("tick %d ended the monitor: %s", i, s.Row.EndReason)
		}
		if s.Notice != nil {
			n++
		}
		m = s.Row
	}
	return m, n
}

func TestRepeatedOutputIsDelivered(t *testing.T) {
	r := withCommand(every(time.Minute))
	for name, c := range map[string]struct {
		checks []domain.Check
		want   int
	}{
		"A, empty, A: twice":          {checks: []domain.Check{printed("A"), quiet, printed("A")}, want: 2},
		"blank, A, newline, A: twice": {checks: []domain.Check{printed(" \n"), printed("A"), printed("\n"), printed("A")}, want: 2},
		"A, A: once":                  {checks: []domain.Check{printed("A"), printed("A")}, want: 1},
		"A, error, A: once":           {checks: []domain.Check{printed("A"), timedOut, printed("A")}, want: 1},
		"A, offline, A: once":         {checks: []domain.Check{printed("A"), offline, printed("A")}, want: 1},
		"A, B, A: three times":        {checks: []domain.Check{printed("A"), printed("B"), printed("A")}, want: 3},
	} {
		t.Run(name, func(t *testing.T) {
			m, n := notices(t, admit(t, r), c.checks...)
			if n != c.want {
				t.Fatalf("%d notices, want %d", n, c.want)
			}
			if m.Fires != c.want {
				t.Fatalf("fires %d, want %d", m.Fires, c.want)
			}
		})
	}
}

func TestErrorsEndOnlyWhenConsecutive(t *testing.T) {
	m := admit(t, withCommand(every(time.Minute)))
	m, _ = notices(t, m, timedOut, timedOut, timedOut, timedOut, quiet, timedOut)
	if m.CheckErrors != 1 || m.LastError == "" {
		t.Fatalf("errors %d, last %q", m.CheckErrors, m.LastError)
	}
	m, _ = notices(t, m, timedOut, timedOut, timedOut)
	s := tick(m, printed("boom"))
	if !s.Row.Active() || s.Row.CheckErrors != 0 || s.Row.LastError != "" {
		t.Fatalf("an event does not clear the errors: %+v", s.Row)
	}
	m, _ = notices(t, s.Row, timedOut, timedOut, timedOut, timedOut)
	last := tick(m, domain.Check{Started: true, Exit: exited(127)})
	if last.Row.EndReason != domain.EndCheckFailing || !last.Visible || !last.Row.EndedAt.Equal(m.NextAt.Add(time.Second)) {
		t.Fatalf("fifth error: %+v", last.Row)
	}
	want := &inboxdomain.MonitorNotice{ID: string(m.ID), Description: "watch CI", Status: inboxdomain.MonitorCheckFailing,
		Error: last.Row.LastError}
	if !reflect.DeepEqual(last.Notice, want) || last.Row.LastError == "" {
		t.Fatalf("status notice %+v, want %+v", last.Notice, want)
	}
	if !last.Row.NextAt.Equal(m.NextAt) || !last.Row.LastTickAt.Equal(m.NextAt) {
		t.Fatalf("an ending tick keeps its next_at and names itself to release: %+v", last.Row)
	}
}

func TestOfflineIsNotAnError(t *testing.T) {
	m := admit(t, withCommand(every(time.Minute)))
	m, _ = notices(t, m, timedOut)
	s := tick(m, offline)
	if !s.Row.Active() || s.Row.CheckErrors != 1 || s.Row.LastError != m.LastError || s.Notice != nil || s.Visible {
		t.Fatalf("offline tick %+v", s)
	}
	if !s.Row.NextAt.Equal(m.NextAt.Add(time.Minute)) || !s.Row.LastCheckedAt.Equal(m.LastCheckedAt) {
		t.Fatalf("offline next %v, checked %v", s.Row.NextAt, s.Row.LastCheckedAt)
	}
}

func TestEventNotice(t *testing.T) {
	m := admit(t, withCommand(every(time.Minute)))
	m, _ = notices(t, m, printed("A"))
	at := m.NextAt.Add(time.Second)
	s := m.Advance(domain.Classify(printed("B\n"), m.LastEventHash), at)
	exit := 1
	want := &inboxdomain.MonitorNotice{ID: string(m.ID), Description: "watch CI", Prompt: "report the result",
		Status: inboxdomain.MonitorFired, Fire: 2, Exit: &exit, Output: "B\n"}
	if !reflect.DeepEqual(s.Notice, want) {
		t.Fatalf("notice %+v, want %+v", s.Notice, want)
	}
	if s.Row.Fires != 2 || !s.Row.LastFiredAt.Equal(at) || !s.Row.LastCheckedAt.Equal(at) || s.Row.LastEventHash != hashOf("B\n") || !s.Visible {
		t.Fatalf("row %+v", s.Row)
	}
	if !s.Row.NextAt.Equal(m.NextAt.Add(time.Minute)) {
		t.Fatalf("next %v", s.Row.NextAt)
	}
}

func TestNoCommandDeliversEveryTick(t *testing.T) {
	m := admit(t, every(10*time.Minute))
	for i := 1; i <= 3; i++ {
		s := m.Advance(noCommand, m.NextAt)
		if s.Notice == nil || s.Notice.Fire != i || s.Notice.Exit != nil || s.Notice.Output != "" || s.Notice.Prompt != "report the result" {
			t.Fatalf("tick %d notice %+v", i, s.Notice)
		}
		if !s.Row.Active() || s.Row.Fires != i || !s.Row.LastTickAt.IsZero() || !s.Row.LastCheckedAt.IsZero() {
			t.Fatalf("tick %d row %+v", i, s.Row)
		}
		m = s.Row
	}
	if !m.NextAt.Equal(t0.Add(40 * time.Minute)) {
		t.Fatalf("next %v", m.NextAt)
	}
}

func TestOneTimeMonitors(t *testing.T) {
	t.Run("at ends done on a quiet check", func(t *testing.T) {
		s := tick(admit(t, withCommand(once(time.Hour))), quiet)
		if s.Row.EndReason != domain.EndDone || s.Notice != nil || !s.Visible {
			t.Fatalf("%+v", s)
		}
	})
	t.Run("at ends done on a repeat", func(t *testing.T) {
		m := admit(t, withCommand(once(time.Hour)))
		m.LastEventHash = hashOf("A")
		if s := tick(m, printed("A")); s.Row.EndReason != domain.EndDone || s.Notice != nil {
			t.Fatalf("%+v", s)
		}
	})
	t.Run("at delivers an event, then ends done", func(t *testing.T) {
		s := tick(admit(t, withCommand(once(time.Hour))), printed("failed"))
		if s.Row.EndReason != domain.EndDone || s.Notice == nil || s.Notice.Fire != 1 || s.Row.Fires != 1 {
			t.Fatalf("%+v", s)
		}
	})
	t.Run("at without a command delivers, then ends done", func(t *testing.T) {
		m := admit(t, once(time.Hour))
		s := m.Advance(noCommand, m.NextAt)
		if s.Row.EndReason != domain.EndDone || s.Notice == nil || s.Notice.Exit != nil {
			t.Fatalf("%+v", s)
		}
	})
	t.Run("not recurring: a quiet check keeps it, a delivery ends it", func(t *testing.T) {
		r := withCommand(every(time.Minute))
		r.Recurring = boolean(false)
		m, n := notices(t, admit(t, r), quiet, quiet, timedOut, offline)
		if n != 0 {
			t.Fatalf("%d notices", n)
		}
		s := tick(m, printed("A"))
		if s.Row.EndReason != domain.EndDone || s.Notice == nil {
			t.Fatalf("%+v", s)
		}
	})
	t.Run("not recurring without a command ends on its first tick", func(t *testing.T) {
		r := every(time.Minute)
		r.Recurring = boolean(false)
		m := admit(t, r)
		if s := m.Advance(noCommand, m.NextAt); s.Row.EndReason != domain.EndDone || s.Notice == nil {
			t.Fatalf("%+v", s)
		}
	})
}

func TestOneTimeRetriesUntilExpiry(t *testing.T) {
	r := withCommand(once(time.Hour))
	r.ExpiresInMS = msOf(time.Hour + 2*time.Minute + 2*time.Second)
	m := admit(t, r)
	s := tick(m, timedOut)
	if !s.Row.Active() || s.Row.CheckErrors != 1 || !s.Row.NextAt.Equal(m.NextAt.Add(time.Second+time.Minute)) {
		t.Fatalf("first retry %+v", s.Row)
	}
	s = tick(s.Row, offline)
	if !s.Row.Active() || s.Row.CheckErrors != 1 || s.Visible || !s.Row.NextAt.Equal(t0.Add(time.Hour+2*time.Minute+2*time.Second)) {
		t.Fatalf("offline retry %+v", s.Row)
	}
	s = tick(s.Row, offline)
	if s.Row.EndReason != domain.EndExpired || s.Notice != nil || !s.Visible {
		t.Fatalf("a retry past the expiry ends it: %+v", s)
	}
}

func TestOneTimeRetryAtTheExpiryRuns(t *testing.T) {
	r := withCommand(once(time.Hour))
	r.ExpiresInMS = msOf(time.Hour + time.Minute + time.Second)
	m := admit(t, r)
	s := tick(m, offline)
	if !s.Row.Active() || !s.Row.NextAt.Equal(s.Row.ExpiresAt) {
		t.Fatalf("retry at the expiry %+v", s.Row)
	}
	if s = tick(s.Row, printed("late")); s.Row.EndReason != domain.EndDone || s.Notice == nil {
		t.Fatalf("%+v", s)
	}
}

func TestIntervalExpiry(t *testing.T) {
	r := withCommand(every(10 * time.Minute))
	r.ExpiresInMS = msOf(25 * time.Minute)
	m := admit(t, r)
	m, _ = notices(t, m, quiet)
	if s := m.Advance(domain.Classify(quiet, ""), m.NextAt); !s.Row.NextAt.Equal(m.ExpiresAt) {
		t.Fatalf("the beat after the last is cut to the expiry: %v", s.Row.NextAt)
	} else {
		m = s.Row
	}
	s := m.Advance(domain.Classify(printed("A"), ""), m.NextAt)
	if s.Row.EndReason != domain.EndExpired || s.Notice == nil || !s.Visible {
		t.Fatalf("the tick at the expiry checks, then ends: %+v", s)
	}
}

func TestLateTickPastTheExpiryIsTheLast(t *testing.T) {
	r := withCommand(every(10 * time.Minute))
	r.ExpiresInMS = msOf(25 * time.Minute)
	m := admit(t, r)
	s := m.Advance(domain.Classify(quiet, ""), m.ExpiresAt.Add(time.Minute))
	if s.Row.EndReason != domain.EndExpired || s.Notice != nil {
		t.Fatalf("%+v", s)
	}
}

func TestMissedBeatsCatchUpOnce(t *testing.T) {
	m := admit(t, withCommand(every(10*time.Minute)))
	s := m.Advance(domain.Classify(quiet, ""), t0.Add(3*time.Hour+time.Second))
	if !s.Row.NextAt.Equal(t0.Add(3*time.Hour + 10*time.Minute)) {
		t.Fatalf("next %v", s.Row.NextAt)
	}
}

func TestTickMovesPastItsKeyWhenTheClockIsBehind(t *testing.T) {
	for name, m := range map[string]domain.Monitor{
		"interval": admit(t, withCommand(every(time.Minute))),
		"at":       admit(t, withCommand(once(time.Hour))),
	} {
		t.Run(name, func(t *testing.T) {
			s := m.Advance(domain.Classify(timedOut, ""), m.NextAt.Add(-time.Hour))
			if !s.Row.NextAt.After(m.NextAt) {
				t.Fatalf("next %v did not move past the tick %v", s.Row.NextAt, m.NextAt)
			}
		})
	}
}

func TestEnds(t *testing.T) {
	m := admit(t, withCommand(every(time.Minute)))
	m.LastTickAt = t0.Add(-time.Minute)
	t.Run("gone", func(t *testing.T) {
		o := domain.Classify(gone, "")
		o.Error = "the sandbox was removed"
		s := m.Advance(o, m.NextAt)
		want := &inboxdomain.MonitorNotice{ID: string(m.ID), Description: "watch CI", Status: inboxdomain.MonitorEnvironmentGone,
			Error: "the sandbox was removed"}
		if s.Row.EndReason != domain.EndEnvironmentGone || !reflect.DeepEqual(s.Notice, want) || !s.Visible {
			t.Fatalf("%+v", s)
		}
		if !s.Row.LastTickAt.Equal(m.NextAt) {
			t.Fatalf("a started tick is the one to release: %v", s.Row.LastTickAt)
		}
	})
	t.Run("branch deleted", func(t *testing.T) {
		s := m.Advance(domain.Outcome{Verdict: domain.BranchDeleted}, m.NextAt)
		if s.Row.EndReason != domain.EndBranchDeleted || s.Notice != nil || !s.Visible || s.Row.Status() != "branch_deleted" {
			t.Fatalf("%+v", s)
		}
		if !s.Row.LastTickAt.Equal(m.LastTickAt) {
			t.Fatalf("an unstarted tick keeps the last one to release: %v", s.Row.LastTickAt)
		}
	})
	t.Run("branch deleted after the check ran", func(t *testing.T) {
		s := m.Advance(domain.Outcome{Verdict: domain.BranchDeleted, Started: true}, m.NextAt)
		if s.Row.EndReason != domain.EndBranchDeleted || !s.Row.LastTickAt.Equal(m.NextAt) || s.Row.Fires != 0 {
			t.Fatalf("%+v", s.Row)
		}
	})
}

func TestVisibility(t *testing.T) {
	m := admit(t, withCommand(every(time.Minute)))
	if s := tick(m, quiet); s.Visible {
		t.Fatal("a quiet tick is visible")
	}
	failing := tick(m, timedOut)
	if !failing.Visible {
		t.Fatal("an error is not visible")
	}
	if s := tick(failing.Row, quiet); !s.Visible {
		t.Fatal("clearing an error is not visible")
	}
	m.LastEventHash = hashOf("A")
	if s := tick(m, printed("A")); s.Visible {
		t.Fatal("a repeat is visible")
	}
}

func TestStartedTickIsRecorded(t *testing.T) {
	m := admit(t, withCommand(every(time.Minute)))
	s := tick(m, quiet)
	if !s.Row.LastTickAt.Equal(m.NextAt) {
		t.Fatalf("last tick %v", s.Row.LastTickAt)
	}
	unstarted := domain.Check{Fault: domain.StartFailed, Detail: "refused"}
	if s2 := tick(s.Row, unstarted); !s2.Row.LastTickAt.Equal(m.NextAt) {
		t.Fatalf("an unstarted tick replaced the last one: %v", s2.Row.LastTickAt)
	}
}

func TestDue(t *testing.T) {
	m := admit(t, withCommand(every(time.Minute)))
	now := m.NextAt.Add(time.Second)
	if s := tick(m, quiet); !s.Due(now).Equal(s.Row.NextAt) {
		t.Fatalf("an active row is due at its next tick: %v", s.Due(now))
	}
	if s := m.Advance(domain.Outcome{Verdict: domain.BranchDeleted}, now); !s.Due(now).Equal(now) {
		t.Fatalf("an ended row is due now: %v", s.Due(now))
	}
}
