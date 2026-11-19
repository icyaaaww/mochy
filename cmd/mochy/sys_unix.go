//go:build unix

package main

import (
	"errors"
	"os"
	"syscall"
)

// privileged reports running as root.
func privileged() bool { return os.Geteuid() == 0 }

// lockFile takes an exclusive, non-blocking flock that the kernel releases
// when the process exits, however it exits.
func lockFile(f *os.File) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return errLocked
	}
	return err
}
