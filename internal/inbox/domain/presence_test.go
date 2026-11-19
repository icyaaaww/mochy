package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func watch(t *testing.T, p *Presence, client string, seq int64, watching bool, at time.Time) bool {
	t.Helper()
	_, applied, err := p.Report(ClientReport{Client: client, Watching: watching, Seq: seq}, at)
	if err != nil {
		t.Fatal(err)
	}
	return applied
}

// Port of TestQuestionRegistry_PresenceValidation.
func TestPresenceValidation(t *testing.T) {
	tests := []struct {
		name string
		r    ClientReport
	}{
		{"no client", ClientReport{Watching: true}},
		{"client too long", ClientReport{Client: strings.Repeat("c", 65), Watching: true}},
		{"negative seq", ClientReport{Client: "c", Seq: -1}},
	}
	for _, tt := range tests {
		p := NewPresence(PresenceKey{"o1", "r1"})
		if _, _, err := p.Report(tt.r, t0); !errors.Is(err, ErrInvalidPresence) {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
	p := NewPresence(PresenceKey{"o1", "r1"})
	if _, _, err := p.Report(ClientReport{Client: strings.Repeat("c", 64)}, t0); err != nil {
		t.Errorf("64-byte client: %v", err)
	}
}

// Port of TestQuestionRegistry_PresenceSeqOrdering: an older report from
// the same client is ignored, seq 0 always applies, clients are separate.
func TestPresenceSeqOrdering(t *testing.T) {
	p := NewPresence(PresenceKey{"o1", "r1"})
	watch(t, &p, "tab", 5, true, t0)
	if watch(t, &p, "tab", 3, false, t0.Add(time.Second)) {
		t.Fatal("an older report applied")
	}
	if !p.WatchedAt(t0.Add(10 * time.Second)) {
		t.Fatal("the older stop ended the lease")
	}
	if !watch(t, &p, "other", 1, false, t0.Add(time.Second)) || !p.WatchedAt(t0.Add(10*time.Second)) {
		t.Fatal("another client's stop ended this one's lease")
	}
	if !watch(t, &p, "tab", 0, false, t0.Add(2*time.Second)) || p.WatchedAt(t0.Add(3*time.Second)) {
		t.Fatal("an unordered stop did not apply")
	}
	if got := p.Lease("tab").Seq; got != 5 {
		t.Errorf("seq = %d, want the newest 5", got)
	}
}

// memory-1#28: while a client watches the question does not time out; once
// the reports stop, the away clock runs from the end of the lease.
func TestWatchedQuestionWaits(t *testing.T) {
	q := askQ(t, "r1", "c1", func(s *AskSpec) { s.Policy = AwayPolicy{AwayTimeout: DefaultAwayTimeout} })
	p := NewPresence(q.PresenceKey())
	for at := time.Duration(0); at <= 2*time.Minute; at += 10 * time.Second {
		watch(t, &p, "tab", 0, true, t0.Add(at))
		if q.Due(t0.Add(at), p) {
			t.Fatalf("timed out at +%s while watched", at)
		}
	}
	last := t0.Add(2*time.Minute + PresenceLease)
	if got := q.Deadline(p); !got.Equal(last.Add(DefaultAwayTimeout)) {
		t.Fatalf("deadline %s, want lease end + 30s", got)
	}
	if !q.Due(last.Add(DefaultAwayTimeout), p) {
		t.Fatal("not due after the window")
	}
}

// A report that stops watching starts the away clock at once.
func TestStopWatchingStartsClock(t *testing.T) {
	q := askQ(t, "r1", "c1", func(s *AskSpec) { s.Policy = AwayPolicy{AwayTimeout: DefaultAwayTimeout} })
	p := NewPresence(q.PresenceKey())
	watch(t, &p, "tab", 1, true, t0)
	watch(t, &p, "tab", 2, false, t0.Add(5*time.Second))
	if got, want := q.Deadline(p), t0.Add(35*time.Second); !got.Equal(want) {
		t.Fatalf("deadline %s, want %s", got, want)
	}
}

// Port of TestQuestionRegistry_EngagedUsesLongWindowAndHidesCountdown.
func TestEngagedUsesLongWindowAndHidesCountdown(t *testing.T) {
	q := askQ(t, "r1", "c1", func(s *AskSpec) { s.Policy = AwayPolicy{AwayTimeout: DefaultAwayTimeout} })
	p := NewPresence(q.PresenceKey())
	if _, window, ok := q.Countdown(p, t0); !ok || window != DefaultAwayTimeout {
		t.Fatalf("unwatched, unengaged: countdown %v %s", ok, window)
	}
	watch(t, &p, "tab", 0, true, t0)
	if _, _, ok := q.Countdown(p, t0); ok {
		t.Fatal("countdown shown while watched")
	}
	if !q.Engage() {
		t.Fatal("engage did not change")
	}
	if q.Engage() {
		t.Fatal("engage is not sticky")
	}
	away := t0.Add(PresenceLease)
	if _, _, ok := q.Countdown(p, away.Add(time.Second)); ok {
		t.Fatal("countdown shown once engaged")
	}
	if got := q.Deadline(p); !got.Equal(away.Add(EngagedWindow)) {
		t.Fatalf("engaged deadline %s, want lease end + 30m", got)
	}
	if q.Due(away.Add(10*time.Minute), p) {
		t.Fatal("engaged question timed out after 10 minutes away")
	}
}

// The old ask_user.engaged_timeout_seconds set the engaged window (910e189
// internal/conf/conf.go:53); the policy carries it, zero is 30 minutes,
// and it never shortens the away timeout.
func TestEngagedWindowFromPolicy(t *testing.T) {
	for _, c := range []struct {
		policy AwayPolicy
		want   time.Duration
	}{
		{AwayPolicy{AwayTimeout: DefaultAwayTimeout}, EngagedWindow},
		{AwayPolicy{AwayTimeout: DefaultAwayTimeout, EngagedTimeout: 15 * time.Minute}, 15 * time.Minute},
		{AwayPolicy{AwayTimeout: time.Hour, EngagedTimeout: 15 * time.Minute}, time.Hour},
	} {
		q := askQ(t, "r1", "c1", func(s *AskSpec) { s.Policy = c.policy })
		q.Engage()
		if got := q.Window(); got != c.want {
			t.Errorf("%+v: engaged window %v, want %v", c.policy, got, c.want)
		}
	}
}

// Ports of TestQuestionRegistry_RestartKeepsEngagedWindow and
// TestQuestionRegistryReconnectRestartsAwayWindow (row 7): an engaged
// question loaded at minute 29 gets a full window from the load.
func TestRestartGivesFullWindow(t *testing.T) {
	q := askQ(t, "r1", "c1", func(s *AskSpec) { s.Policy = AwayPolicy{AwayTimeout: DefaultAwayTimeout} })
	q.Engage()
	s, err := RestoreQuestion(q.Snapshot())
	if err != nil || !s.Engaged() {
		t.Fatalf("restore lost engaged: %v %v", s.Engaged(), err)
	}
	p := NewPresence(q.PresenceKey())
	load := t0.Add(29 * time.Minute)
	if !s.RestartAwayClock(load) {
		t.Fatal("restart did not move the clock")
	}
	if got := s.Deadline(p); !got.Equal(load.Add(EngagedWindow)) {
		t.Fatalf("deadline %s, want load + 30m", got)
	}
	if s.RestartAwayClock(load.Add(-time.Minute)) {
		t.Fatal("an earlier load moved the clock back")
	}
}

func TestRestoreQuestionRejects(t *testing.T) {
	q := askQ(t, "r1", "c1", func(*AskSpec) {})
	for name, edit := range map[string]func(*QuestionSnapshot){
		"no owner":     func(s *QuestionSnapshot) { s.Spec.Owner = "" },
		"no tool call": func(s *QuestionSnapshot) { s.Spec.ToolCallID = "" },
		"unknown kind": func(s *QuestionSnapshot) { s.Spec.Intent.Kind = "lost" },
	} {
		s := q.Snapshot()
		edit(&s)
		if _, err := RestoreQuestion(s); !errors.Is(err, ErrInvalidSnapshot) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
