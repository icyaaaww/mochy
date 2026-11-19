//go:build windows

package main

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// privileged reports running elevated, as an administrator.
func privileged() bool { return windows.GetCurrentProcessToken().IsElevated() }

// lockFile takes an exclusive, non-blocking lock that Windows releases when
// the process exits, however it exits.
func lockFile(f *os.File) error {
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, &windows.Overlapped{})
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return errLocked
	}
	return err
}
