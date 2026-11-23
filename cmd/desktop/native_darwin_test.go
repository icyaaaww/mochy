//go:build darwin

package main

import (
	"os/exec"
	"strings"
	"testing"
)

// assertions is the system's list of power assertions, as pmset prints it.
func assertions(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("pmset", "-g", "assertions").Output()
	if err != nil {
		t.Fatalf("pmset: %v", err)
	}
	return string(out)
}

// While runs go on the system holds off idle sleep for Mochy, and lets go
// once they end; asking twice for the same state changes nothing.
func TestAwakeHoldsIdleSleepWhileOn(t *testing.T) {
	const reason = "Mochy is running tasks"
	var a awake
	a.hold(true)
	a.hold(true)
	if got := assertions(t); !strings.Contains(got, reason) || !strings.Contains(got, "PreventUserIdleSystemSleep") {
		t.Fatalf("no idle sleep assertion for Mochy:\n%s", got)
	}
	a.hold(false)
	a.hold(false)
	if got := assertions(t); strings.Contains(got, reason) {
		t.Fatalf("assertion still held after release:\n%s", got)
	}
}
