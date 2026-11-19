//go:build unix

package sqlite

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/mochyai/mochy/internal/store"
)

// lockDir takes an exclusive flock on <dir>/store.lock. The kernel drops it
// when the process dies, so a crash never leaves the directory locked.
func lockDir(dir string) (unlock func() error, err error) {
	f, err := os.OpenFile(lockPath(dir), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%w: %s", store.ErrLocked, dir)
		}
		return nil, err
	}
	return f.Close, nil
}
