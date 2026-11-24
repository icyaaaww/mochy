//go:build linux

package main

import "github.com/wailsapp/wails/v3/pkg/application"

// awake would hold the system awake while tasks run; Linux desktops have
// no first release yet, so it holds nothing there.
type awake struct{}

func (*awake) hold(bool) {}

// rememberFrame keeps nothing on Linux yet.
func rememberFrame(application.Window) {}

// sessionEnding is false: no quit on Linux is known to be the system's.
func sessionEnding() bool { return false }
