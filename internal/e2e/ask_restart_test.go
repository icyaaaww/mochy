//go:build e2e

package e2e

import (
	"path/filepath"
	"testing"
	"time"
)

// timedOut matches the question event that says the question timed out.
func timedOut(t *testing.T) func(event) bool {
	return func(e event) bool {
		asks := askStatuses(t, []event{e})
		return len(asks) == 1 && asks[0].Status == "timed_out"
	}
}

// A second process booting over the same PostgreSQL while the first one
// serves leaves the pending question's away clock alone: the first
// process observed the user throughout, so the question times out one
// window after it was asked, not one window after the second boot.
func TestAskAwayClockSurvivesSecondBoot(t *testing.T) {
	const window, gap = 12 * time.Second, 4 * time.Second
	dsn := pgEngine.dsn(t)
	dir := t.TempDir()
	flags := []string{"--ask-away-timeout", window.String()}
	_, _, _, st, _ := askOn(t, "A", dsn, filepath.Join(dir, "a"), flags...)
	asked := time.Now()
	time.Sleep(gap)
	startServer(t, "B", dsn, filepath.Join(dir, "b"), flags...)
	if booted := time.Since(asked); booted >= window {
		t.Fatalf("B booted %s after the question, past its %s window: nothing was checked", booted, window)
	}
	st.until(t, timedOut(t))
	if took := time.Since(asked); took >= window+gap/2 {
		t.Fatalf("timed out %s after the question asked with a %s window: B's boot restarted it", took, window)
	}
}

// A process that starts while no other process is alive gives a pending
// question a fresh window: nobody observed the user while none ran.
func TestAskAwayClockRestartsAfterGap(t *testing.T) {
	const window = 6 * time.Second
	for _, eng := range []engine{sqliteEngine, pgEngine} {
		t.Run(eng.name, func(t *testing.T) {
			dsn := eng.dsn(t)
			dir := t.TempDir()
			flags := []string{"--ask-away-timeout", window.String()}
			a, _, adm, st, _ := askOn(t, "A", dsn, filepath.Join(dir, "a"), flags...)
			asked := time.Now()
			st.close()
			a.terminate()
			time.Sleep(time.Until(asked.Add(window + time.Second)))
			b := startServer(t, "B", dsn, filepath.Join(dir, "b"), flags...)
			booted := time.Now()
			b.follow(adm.Exec, "").until(t, timedOut(t))
			if took := time.Since(booted); took < window/2 {
				t.Fatalf("timed out %s after B booted, inside the fresh %s window", took, window)
			}
		})
	}
}
