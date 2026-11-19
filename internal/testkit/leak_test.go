package testkit

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
)

// The leak tests read every goroutine of the binary, so none of this
// package's tests run in parallel; the binary itself checks it leaks nothing.
func TestMain(m *testing.M) { os.Exit(NoLeaks(m.Run)) }

// parkedUntil blocks until release closes; its name marks the goroutine in
// stack traces.
func parkedUntil(release chan struct{}) { <-release }

// startParked starts a parked goroutine and returns once it is running.
func startParked(release chan struct{}) {
	running := make(chan struct{})
	go func() { close(running); parkedUntil(release) }()
	<-running
}

const shortWait = 50 * time.Millisecond

func TestNoLeaksReportsGoroutineStillRunning(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	var out bytes.Buffer
	code := noLeaks(&out, func() int { startParked(release); return 0 }, shortWait)
	if code != 1 {
		t.Fatalf("code %d, want 1 for a goroutine left running", code)
	}
	if !strings.Contains(out.String(), "parkedUntil") || !strings.Contains(out.String(), "1 goroutine(s)") {
		t.Fatalf("report should count the leak and show its stack:\n%s", out.String())
	}
}

func TestNoLeaksWaitsForGoroutinesEndingLate(t *testing.T) {
	var out bytes.Buffer
	code := noLeaks(&out, func() int {
		release := make(chan struct{})
		startParked(release)
		// Ends after run has returned, while the check is still waiting.
		time.AfterFunc(20*time.Millisecond, func() { close(release) })
		return 0
	}, Patience)
	if code != 0 {
		t.Fatalf("code %d for a goroutine that ended within the wait:\n%s", code, out.String())
	}
}

func TestNoLeaksIgnoresGoroutinesFromBefore(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	startParked(release)
	var out bytes.Buffer
	if code := noLeaks(&out, func() int { return 0 }, shortWait); code != 0 {
		t.Fatalf("code %d; a goroutine running before the tests is not theirs:\n%s", code, out.String())
	}
}

func TestNoLeaksKeepsFailingCode(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	var out bytes.Buffer
	// An hour-long wait would run into the test timeout: a failing run must
	// return without waiting for its goroutines.
	code := noLeaks(&out, func() int { startParked(release); return 3 }, time.Hour)
	if code != 3 || out.Len() != 0 {
		t.Fatalf("code %d, report %q; want the run's own code and no leak report", code, out.String())
	}
}
