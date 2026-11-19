//go:build unix

package data

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/mochyai/mochy/internal/host/app"
)

// TryLock takes an exclusive flock on instance.lock without waiting. The
// kernel drops it when the process dies, so a crash never leaves it held.
func (d *Dir) TryLock() (release func(), err error) {
	f, err := os.OpenFile(filepath.Join(d.path, lockFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("statedir: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%w: %s", app.ErrInstanceLocked, d.path)
		}
		return nil, fmt.Errorf("statedir: lock: %w", err)
	}
	return func() { _ = f.Close() }, nil
}
