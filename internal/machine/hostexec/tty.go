//go:build darwin || linux

package hostexec

import (
	"os"
	"syscall"
	"unsafe"
)

// openTTY opens a PTY pair sized rows x cols (unsized when either is 0).
func openTTY(rows, cols uint16) (master, slave *os.File, err error) {
	master, name, err := openPTY()
	if err != nil {
		return nil, nil, err
	}
	slave, err = os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	if rows > 0 && cols > 0 {
		if err := setSize(master, rows, cols); err != nil {
			master.Close()
			slave.Close()
			return nil, nil, err
		}
	}
	return master, slave, nil
}

// ioctl runs on the raw fd through SyscallConn, which (unlike Fd) keeps the
// file non-blocking so Close still interrupts a Read. arg stays an
// unsafe.Pointer until the call so the GC tracks it.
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
