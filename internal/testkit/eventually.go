// Package testkit holds helpers every test package shares: waiting for a
// condition with a deadline, checking a test binary leaves no goroutine
// behind, and capturing what the default logger writes. archtest allows
// only tests to import it.
package testkit

import (
	"errors"
	"testing"
	"time"
)

// Patience is the deadline tests wait with for something that should happen
// promptly. It is generous because a loaded host under -race can be slow; a
// wait that runs into it is a failure, never a retry.
const Patience = 10 * time.Second

// poll is the interval between checks. Inside a synctest bubble the sleep
// advances the fake clock, so a wait costs no real time there.
const poll = 5 * time.Millisecond

var errNotYet = errors.New("condition still false")

// Eventually calls cond until it returns true and fails the test with
// Fatalf if that has not happened by timeout. what names the awaited state in
// the failure message. cond runs on the calling goroutine and is checked once
// more at the deadline, so a condition that turns true just in time passes.
func Eventually(tb testing.TB, what string, timeout time.Duration, cond func() bool) {
	tb.Helper()
	EventuallyNoError(tb, what, timeout, func() error {
		if cond() {
			return nil
		}
		return errNotYet
	})
}

// EventuallyNoError is Eventually for a condition that says why it does not
// hold yet: it calls check until it returns nil, and on timeout the failure
// message carries the last error check returned.
func EventuallyNoError(tb testing.TB, what string, timeout time.Duration, check func() error) {
	tb.Helper()
	start := time.Now()
	calls := 0
	var err error
	if !waitUntil(timeout, func() bool {
		calls++
		err = check()
		return err == nil
	}) {
		tb.Fatalf("waited %v (%d checks) for %s: %v", time.Since(start), calls, what, err)
	}
}

// waitUntil calls cond until it returns true and reports whether it did by
// timeout. cond is called at least once and once more at the deadline.
func waitUntil(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(min(poll, time.Until(deadline)))
	}
}
