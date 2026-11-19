//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// enableANSI reports whether console f takes ANSI escapes, turning on
// virtual terminal processing for consoles that have it off (conhost before
// Windows Terminal). A console that refuses it gets plain text.
func enableANSI(f *os.File) bool {
	h := windows.Handle(f.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil {
		return false
	}
	if mode&windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING != 0 {
		return true
	}
	return windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}
