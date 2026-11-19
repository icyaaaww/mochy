//go:build darwin || linux

package fake

import (
	"os"
	"syscall"
	"unsafe"
)

// ioctl runs on the raw fd through SyscallConn, which (unlike Fd) leaves
// the file in non-blocking mode so Close can still interrupt a Read.
// arg stays an unsafe.Pointer until the call so the GC tracks it.
func ioctl(f *os.File, req uintptr, arg unsafe.Pointer) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var errno syscall.Errno
	if err := rc.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg))
	}); err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}

type winsize struct{ rows, cols, xpixel, ypixel uint16 }

func setSize(f *os.File, rows, cols uint16) error {
	ws := winsize{rows: rows, cols: cols}
	return ioctl(f, syscall.TIOCSWINSZ, unsafe.Pointer(&ws))
}
