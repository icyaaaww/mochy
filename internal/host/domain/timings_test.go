package domain

import (
	"errors"
	"testing"
	"time"
)

func TestPlanTimings(t *testing.T) {
	def := DefaultTimings()
	// The drain grace is the old shutdown budget, 20s (910e189 conf.go:227).
	if def != (Timings{LivenessTTL: 45 * time.Second, DrainGrace: 20 * time.Second, DrainProbeDelay: 5 * time.Second}) {
		t.Fatalf("DefaultTimings = %+v, want 30s/20s/5s", def)
	}
	with := func(f func(*Timings)) Timings { tm := def; f(&tm); return tm }
	tests := []struct {
		name    string
		tm      Timings
		wantErr error
	}{
		{"defaults", def, nil},
		{"short lease for tests", with(func(t *Timings) { t.LivenessTTL = 3 * time.Second }), nil},
		{"minimum lease", with(func(t *Timings) { t.LivenessTTL = MinLivenessTTL }), nil},
		{"no probe delay", with(func(t *Timings) { t.DrainProbeDelay = 0 }), nil},
		{"zero value", Timings{}, ErrInvalidConfig},
		{"lease below minimum", with(func(t *Timings) { t.LivenessTTL = MinLivenessTTL - time.Millisecond }), ErrInvalidConfig},
		{"negative lease", with(func(t *Timings) { t.LivenessTTL = -time.Second }), ErrInvalidConfig},
		{"zero grace", with(func(t *Timings) { t.DrainGrace, t.DrainProbeDelay = 0, 0 }), ErrInvalidConfig},
		{"negative probe delay", with(func(t *Timings) { t.DrainProbeDelay = -time.Second }), ErrInvalidConfig},
		{"probe delay fills the grace", with(func(t *Timings) { t.DrainProbeDelay = t.DrainGrace }), ErrInvalidConfig},
		{"ask away set", with(func(t *Timings) { t.AskAway = 150 * time.Millisecond }), nil},
		{"negative ask away", with(func(t *Timings) { t.AskAway = -time.Second }), ErrInvalidConfig},
		{"negative ask engaged", with(func(t *Timings) { t.AskEngaged = -time.Second }), ErrInvalidConfig},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := RawConfig{Form: FormSingle, DSN: "sqlite:/s", BlobDir: "/b", Listen: "127.0.0.1:0", Timings: tt.tm}
			p, err := Plan(BinaryServer, cfg)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Plan err = %v, want %v", err, tt.wantErr)
			}
			if err == nil && p.Timings() != tt.tm {
				t.Fatalf("plan timings = %+v, want %+v", p.Timings(), tt.tm)
			}
		})
	}
}

func TestAskAwayOrDefault(t *testing.T) {
	if got := DefaultTimings().AskAwayOrDefault(); got != 30*time.Second {
		t.Fatalf("default ask away = %s, want 30s", got)
	}
	if got := (Timings{AskAway: time.Minute}).AskAwayOrDefault(); got != time.Minute {
		t.Fatalf("set ask away = %s", got)
	}
}

// Nothing probes the desktop: its defaults are the server's without the
// probe delay.
func TestDesktopTimings(t *testing.T) {
	want := Timings{LivenessTTL: 45 * time.Second, DrainGrace: 20 * time.Second}
	if got := DesktopTimings(); got != want {
		t.Fatalf("DesktopTimings = %+v, want %+v", got, want)
	}
}

// A process's timings are its plan's: before a plan is accepted it has
// none, and no binary's defaults stand in for them.
func TestProcessTimings(t *testing.T) {
	p := NewProcess()
	if got := p.Timings(); got != (Timings{}) {
		t.Fatalf("timings before boot = %+v, want none", got)
	}
	tm := Timings{LivenessTTL: 2 * time.Second, DrainGrace: 3 * time.Second, DrainProbeDelay: time.Second}
	plan, err := Plan(BinaryServer, RawConfig{Form: FormSingle, DSN: "sqlite:/s", BlobDir: "/b",
		Listen: "127.0.0.1:0", Timings: tm})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Boot(plan); err != nil {
		t.Fatal(err)
	}
	if got := p.Timings(); got != tm {
		t.Fatalf("timings after boot = %+v, want %+v", got, tm)
	}
}

// A default probe delay the grace cannot hold is dropped; a set one, or
// one that fits, stays (the old shutdown budget took any positive length).
func TestFitProbeDelay(t *testing.T) {
	for _, c := range []struct {
		name  string
		grace time.Duration
		set   bool
		want  time.Duration
	}{
		{"default fits", 20 * time.Second, false, 5 * time.Second},
		{"default too long", 3 * time.Second, false, 0},
		{"default equals grace", 5 * time.Second, false, 0},
		{"set stays for Validate", 3 * time.Second, true, 5 * time.Second},
	} {
		tm := DefaultTimings()
		tm.DrainGrace = c.grace
		if got := tm.FitProbeDelay(c.set).DrainProbeDelay; got != c.want {
			t.Errorf("%s: probe delay %v, want %v", c.name, got, c.want)
		}
	}
}

func TestLastWriteTimeout(t *testing.T) {
	if WriteTimeout != 30*time.Second {
		t.Fatalf("WriteTimeout = %v, want 30s", WriteTimeout)
	}
}
