//go:build windows

package localfs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

// errSharingViolation is ERROR_SHARING_VIOLATION, which syscall does not name.
const errSharingViolation syscall.Errno = 32

// lockFile opens path with no sharing, which keeps every other opener out
// until Close.
func lockFile(path string) (io.Closer, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, fmt.Errorf("localfs: lock path: %w", err)
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil,
		syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, errSharingViolation) {
		return nil, ErrLocked
	}
	if err != nil {
		return nil, fmt.Errorf("localfs: lock: %w", err)
	}
	return os.NewFile(uintptr(h), path), nil
}

// syncDir is a no-op: Windows cannot sync a directory handle, and NTFS
// journals the metadata change of a link.
func (s *Store) syncDir(string) error { return nil }
