package domain_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/monitor/domain"
)

var t0 = time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)

// origin's Zone is the zone its caller chose for a cron rule; other
// monitors leave it unread.
var origin = domain.Origin{Owner: "o1", Branch: "b2", Tree: "t2", RootBranch: "b1", RootTree: "t1", Exec: "x0123", Zone: time.UTC}

func i64(v int64) *int64          { return &v }
func str(v string) *string        { return &v }
func boolean(v bool) *bool        { return &v }
func msOf(d time.Duration) *int64 { return i64(d.Milliseconds()) }

func every(d time.Duration) domain.Request {
	return domain.Request{Description: "watch CI", Prompt: "report the result", IntervalMS: msOf(d)}
}

func TestAdmitInterval(t *testing.T) {
	r := every(10 * time.Minute)
	m, err := domain.Admit(r, origin, t0.Add(123456789))
	if err != nil {
		t.Fatal(err)
	}
	now := t0.Add(123 * time.Millisecond)
	want := domain.Monitor{ID: domain.NewID("x0123"), Owner: "o1", Branch: "b2", Tree: "t2", RootBranch: "b1", RootTree: "t1",
		CreateExec: "x0123", Description: "watch CI", Prompt: "report the result", Interval: 10 * time.Minute, Anchor: now,
		Recurring: true, ExpiresAt: now.Add(domain.DefaultExpiry), NextAt: now.Add(10 * time.Minute), CreatedAt: now}
	if m != want {
		t.Fatalf("admitted\n%+v\nwant\n%+v", m, want)
	}
	if !m.Active() || m.Once() || m.HasCommand() || m.Status() != "active" {
		t.Fatalf("state of %+v", m)
	}
}

func TestAdmitKeepsTextsTrimmedAndCommandAsGiven(t *testing.T) {
	r := every(time.Minute)
	r.Description, r.Prompt, r.Command = "  watch CI \n", "\treport\n", str("  gh run list | grep fail\n")
	m, err := domain.Admit(r, origin, t0)
	if err != nil {
		t.Fatal(err)
	}
	if m.Description != "watch CI" || m.Prompt != "report" || m.Command != "  gh run list | grep fail\n" {
		t.Fatalf("texts %q %q %q", m.Description, m.Prompt, m.Command)
	}
}

func TestAdmitAt(t *testing.T) {
	at := "2026-12-04T17:30:00.123456+08:00"
	m, err := domain.Admit(domain.Request{Description: "d", Prompt: "p", At: str(at), Recurring: boolean(false)}, origin, t0)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 4, 9, 30, 0, 123000000, time.UTC)
	if !m.Once() || !m.At.Equal(want) || !m.NextAt.Equal(want) || m.Recurring || m.Interval != 0 || !m.Anchor.IsZero() {
		t.Fatalf("at monitor %+v", m)
	}
	if m.At.Location() != time.UTC {
		t.Fatalf("at kept the offset's zone: %v", m.At)
	}
}

func TestAdmitDefaultsAndLimits(t *testing.T) {
	for name, c := range map[string]struct {
		r    func(*domain.Request)
		cmd  bool
		want func(domain.Monitor) bool
	}{
		"recurring defaults to true": {r: func(r *domain.Request) {}, want: func(m domain.Monitor) bool { return m.Recurring }},
		"recurring false kept": {r: func(r *domain.Request) { r.Recurring = boolean(false); r.IntervalMS = msOf(time.Minute) },
			want: func(m domain.Monitor) bool { return !m.Recurring }},
		"expiry 30 days": {r: func(r *domain.Request) { r.ExpiresInMS = msOf(domain.MaxExpiry) },
			want: func(m domain.Monitor) bool { return m.ExpiresAt.Equal(t0.Add(domain.MaxExpiry)) }},
		"interval equal to expiry: first tick at the expiry": {
			r: func(r *domain.Request) { r.ExpiresInMS = msOf(time.Hour); r.IntervalMS = msOf(time.Hour) },
			want: func(m domain.Monitor) bool {
				return m.NextAt.Equal(m.ExpiresAt) && m.ExpiresAt.Equal(t0.Add(time.Hour))
			}},
		"at equal to expiry": {r: func(r *domain.Request) {
			r.IntervalMS, r.At, r.ExpiresInMS = nil, str(t0.Add(time.Hour).Format(time.RFC3339)), msOf(time.Hour)
		}, want: func(m domain.Monitor) bool { return m.NextAt.Equal(m.ExpiresAt) }},
		"at 30 days ahead with expiry 30 days": {r: func(r *domain.Request) {
			r.IntervalMS, r.At, r.ExpiresInMS = nil, str(t0.Add(domain.MaxAhead).Format(time.RFC3339)), msOf(domain.MaxExpiry)
		}, want: func(m domain.Monitor) bool { return m.At.Equal(t0.Add(domain.MaxAhead)) }},
		"command allows one minute": {cmd: true, r: func(r *domain.Request) { r.IntervalMS = msOf(time.Minute) },
			want: func(m domain.Monitor) bool { return m.Interval == time.Minute }},
		"description of 80 characters": {r: func(r *domain.Request) { r.Description = strings.Repeat("监", 80) },
			want: func(m domain.Monitor) bool { return m.Description == strings.Repeat("监", 80) }},
		"prompt and command of 16 KiB": {cmd: true, r: func(r *domain.Request) {
			r.Prompt, r.Command = strings.Repeat("p", 16<<10), str(strings.Repeat("c", 16<<10))
		}, want: func(m domain.Monitor) bool { return len(m.Prompt) == 16<<10 && len(m.Command) == 16<<10 }},
	} {
		t.Run(name, func(t *testing.T) {
			r := every(10 * time.Minute)
			if c.cmd {
				r.Command = str("true")
			}
			c.r(&r)
			m, err := domain.Admit(r, origin, t0)
			if err != nil {
				t.Fatal(err)
			}
			if !c.want(m) {
				t.Fatalf("admitted %+v", m)
			}
		})
	}
}

func TestAdmitRejects(t *testing.T) {
	inFuture := func(d time.Duration) *string { return str(t0.Add(d).Format(time.RFC3339)) }
	for name, c := range map[string]struct {
		r     func(*domain.Request)
		field string
		says  []string
	}{
		"no source":         {r: func(r *domain.Request) { r.IntervalMS = nil }, field: "interval_ms", says: []string{"exactly one"}},
		"two sources":       {r: func(r *domain.Request) { r.At = inFuture(time.Hour) }, field: "interval_ms", says: []string{"exactly one"}},
		"blank description": {r: func(r *domain.Request) { r.Description = " \n\t" }, field: "description", says: []string{"empty"}},
		"long description": {r: func(r *domain.Request) { r.Description = strings.Repeat("监", 81) }, field: "description",
			says: []string{"81 characters", "80"}},
		"blank prompt": {r: func(r *domain.Request) { r.Prompt = "  " }, field: "prompt", says: []string{"empty"}},
		"long prompt": {r: func(r *domain.Request) { r.Prompt = strings.Repeat("p", 16<<10+1) }, field: "prompt",
			says: []string{"16385 bytes", "16384"}},
		"blank command": {r: func(r *domain.Request) { r.Command = str(" \n ") }, field: "command", says: []string{"blank"}},
		"empty command": {r: func(r *domain.Request) { r.Command = str("") }, field: "command", says: []string{"blank"}},
		"long command": {r: func(r *domain.Request) { r.Command = str(strings.Repeat("c", 16<<10+1)) }, field: "command",
			says: []string{"16385 bytes", "16384"}},
		"zero expiry":     {r: func(r *domain.Request) { r.ExpiresInMS = i64(0) }, field: "expires_in_ms", says: []string{"positive"}},
		"negative expiry": {r: func(r *domain.Request) { r.ExpiresInMS = i64(-1) }, field: "expires_in_ms", says: []string{"positive"}},
		"expiry over 30 days": {r: func(r *domain.Request) { r.ExpiresInMS = i64(domain.MaxExpiry.Milliseconds() + 1) },
			field: "expires_in_ms", says: []string{"2592000001", "2592000000"}},
		"expiry of 1e13": {r: func(r *domain.Request) { r.ExpiresInMS = i64(1e13) },
			field: "expires_in_ms", says: []string{"10000000000000 (115740d 17h)"}},
		"expiry of the largest int64": {r: func(r *domain.Request) { r.ExpiresInMS = i64(math.MaxInt64) },
			field: "expires_in_ms", says: []string{"9223372036854775807 (106751991167d 7h)"}},
		"no command, recurring, under 10m": {r: func(r *domain.Request) { r.IntervalMS = msOf(10*time.Minute - time.Millisecond) },
			field: "interval_ms", says: []string{"599999", "600000"}},
		"no command, once, under 1m": {r: func(r *domain.Request) {
			r.IntervalMS, r.Recurring = msOf(time.Minute-time.Millisecond), boolean(false)
		}, field: "interval_ms", says: []string{"59999", "60000"}},
		"command under 1m": {r: func(r *domain.Request) { r.Command, r.IntervalMS = str("true"), msOf(59*time.Second) },
			field: "interval_ms", says: []string{"59000", "60000"}},
		"zero interval":     {r: func(r *domain.Request) { r.IntervalMS = i64(0) }, field: "interval_ms", says: []string{"600000"}},
		"negative interval": {r: func(r *domain.Request) { r.IntervalMS = i64(-600000) }, field: "interval_ms", says: []string{"600000"}},
		"interval over expiry": {r: func(r *domain.Request) {
			r.IntervalMS, r.ExpiresInMS = msOf(2*time.Hour), msOf(time.Hour)
		}, field: "interval_ms", says: []string{"7200000", "3600000"}},
		"interval that would overflow a duration": {r: func(r *domain.Request) { r.IntervalMS = i64(1 << 62) },
			field: "interval_ms", says: []string{"604800000"}},
		"at recurring": {r: func(r *domain.Request) {
			r.IntervalMS, r.At, r.Recurring = nil, inFuture(time.Hour), boolean(true)
		}, field: "recurring", says: []string{"interval_ms"}},
		"stream not recurring": {r: func(r *domain.Request) {
			r.IntervalMS, r.Command, r.Recurring = nil, str("tail -f log"), boolean(false)
		}, field: "recurring", says: []string{"stream", "omit recurring", "interval_ms"}},
		"at without offset": {r: func(r *domain.Request) { r.IntervalMS, r.At = nil, str("2026-12-04T10:00:00") },
			field: "at", says: []string{"offset"}},
		"at not a time": {r: func(r *domain.Request) { r.IntervalMS, r.At = nil, str("tomorrow") }, field: "at", says: []string{"RFC 3339"}},
		"at now":        {r: func(r *domain.Request) { r.IntervalMS, r.At = nil, inFuture(0) }, field: "at", says: []string{"not in the future", "2026-12-04T09:00:00Z"}},
		"at in the past": {r: func(r *domain.Request) { r.IntervalMS, r.At = nil, inFuture(-time.Minute) },
			field: "at", says: []string{"not in the future"}},
		"at over 30 days": {r: func(r *domain.Request) {
			r.IntervalMS, r.At, r.ExpiresInMS = nil, inFuture(domain.MaxAhead+time.Second), msOf(domain.MaxExpiry)
		}, field: "at", says: []string{"30 days"}},
		"at after the default expiry": {r: func(r *domain.Request) { r.IntervalMS, r.At = nil, inFuture(8*24*time.Hour) },
			field: "expires_in_ms", says: []string{"691200000", "2592000000"}},
		"at after the given expiry": {r: func(r *domain.Request) {
			r.IntervalMS, r.At, r.ExpiresInMS = nil, inFuture(time.Hour+time.Second), msOf(time.Hour)
		}, field: "expires_in_ms", says: []string{"3601000"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := every(10 * time.Minute)
			c.r(&r)
			_, err := domain.Admit(r, origin, t0)
			if !errors.Is(err, domain.ErrRejected) {
				t.Fatalf("err %v, want a rejection", err)
			}
			for _, s := range append([]string{c.field}, c.says...) {
				if !strings.Contains(err.Error(), s) {
					t.Fatalf("%q does not say %q", err, s)
				}
			}
		})
	}
}

func TestAdmitActive(t *testing.T) {
	for _, n := range []int{0, domain.MaxActivePerConversation - 1} {
		if err := domain.AdmitActive(n); err != nil {
			t.Fatalf("%d active: %v", n, err)
		}
	}
	for _, n := range []int{domain.MaxActivePerConversation, domain.MaxActivePerConversation + 3} {
		err := domain.AdmitActive(n)
		if !errors.Is(err, domain.ErrRejected) || !strings.Contains(err.Error(), "TaskStop") {
			t.Fatalf("%d active: %v", n, err)
		}
	}
}

func TestNewIDIsDerivedFromTheCall(t *testing.T) {
	a, b := domain.NewID("x1"), domain.NewID("x2")
	if a != domain.NewID(kernel.ExecID("x1")) || a == b {
		t.Fatalf("ids %s %s", a, b)
	}
	if len(a) != 33 || a[0] != 'm' || strings.Trim(string(a[1:]), "0123456789abcdef") != "" {
		t.Fatalf("id %q is not m + 32 lowercase hex", a)
	}
}

func TestKeys(t *testing.T) {
	at := time.Date(2026, 12, 4, 9, 0, 0, 123456789, time.UTC)
	if got := domain.TickKey("mab", at); got != "monitor:mab:1796374800123" {
		t.Fatalf("tick key %q", got)
	}
	if got := domain.WorkKey("mab"); got != "monitor:mab" {
		t.Fatalf("work key %q", got)
	}
}
