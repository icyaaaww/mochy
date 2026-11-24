//go:build darwin

package main

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/ebitengine/purego/objc"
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

// appleEvent is an Apple event of class and id carrying reason, when not
// zero, as an attribute or, asParam, as a parameter.
func appleEvent(class, id, reason uint32, asParam bool) objc.ID {
	desc := objc.ID(objc.GetClass("NSAppleEventDescriptor"))
	ev := desc.Send(objc.RegisterName("appleEventWithEventClass:eventID:targetDescriptor:returnID:transactionID:"),
		class, id, objc.ID(0), int16(-1), int32(0))
	if reason != 0 {
		set := "setAttributeDescriptor:forKeyword:"
		if asParam {
			set = "setParamDescriptor:forKeyword:"
		}
		ev.Send(objc.RegisterName(set), desc.Send(objc.RegisterName("descriptorWithTypeCode:"), reason), uint32(aeQuitReason))
	}
	return ev
}

// A quit the system sends for a logout, restart or shutdown ends the
// session; a quit with no reason (the Dock's), one to quit every app, no
// event at all (the menu, the keyboard, the tray) and any other event do
// not.
func TestEndsSessionOnlyForSessionEnd(t *testing.T) {
	const quitAll = 'q'<<24 | 'u'<<16 | 'i'<<8 | 'a'
	const getURL = 'G'<<24 | 'U'<<16 | 'R'<<8 | 'L'
	for _, tc := range []struct {
		name string
		ev   objc.ID
		want bool
	}{
		{"restart", appleEvent(aeCoreEventClass, aeQuitApplication, aeRestart, false), true},
		{"shutdown", appleEvent(aeCoreEventClass, aeQuitApplication, aeShutDown, false), true},
		{"logout", appleEvent(aeCoreEventClass, aeQuitApplication, aeReallyLogOut, false), true},
		{"restart given as a parameter", appleEvent(aeCoreEventClass, aeQuitApplication, aeRestart, true), true},
		{"quit with no reason", appleEvent(aeCoreEventClass, aeQuitApplication, 0, false), false},
		{"quit every app", appleEvent(aeCoreEventClass, aeQuitApplication, quitAll, false), false},
		{"no event", 0, false},
		{"another event", appleEvent(getURL, getURL, aeRestart, false), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := endsSession(tc.ev); got != tc.want {
				t.Fatalf("endsSession = %v, want %v", got, tc.want)
			}
		})
	}
}
