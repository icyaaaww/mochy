//go:build windows

package sqlite

import (
	"errors"
	"fmt"
	"syscall"

	"github.com/mochyai/mochy/internal/store"
)

// errSharingViolation is ERROR_SHARING_VIOLATION, which syscall does not export.
const errSharingViolation syscall.Errno = 32

// lockDir opens <dir>/store.lock with no sharing. Windows closes the handle
// when the process dies, so a crash never leaves the directory locked.
func lockDir(dir string) (unlock func() error, err error) {
	p, err := syscall.UTF16PtrFromString(lockPath(dir))
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil,
		syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		if errors.Is(err, errSharingViolation) {
			return nil, fmt.Errorf("%w: %s", store.ErrLocked, dir)
		}
		return nil, err
	}
	return func() error { return syscall.CloseHandle(h) }, nil
}
