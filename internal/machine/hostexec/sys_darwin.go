package hostexec

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"syscall"
	"unsafe"
)

// From <sys/ttycom.h>; package syscall does not export them.
const (
	tiocptygrant = 0x20007454
	tiocptyunlk  = 0x20007452
	tiocptygname = 0x40807453
)

// openPTY returns the master and the slave device path.
func openPTY() (*os.File, string, error) {
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, "", err
	}
	var name [128]byte
	for _, op := range []struct {
		req uintptr
		arg unsafe.Pointer
	}{{tiocptygrant, nil}, {tiocptyunlk, nil}, {tiocptygname, unsafe.Pointer(&name[0])}} {
		if err := ioctl(m, op.req, op.arg); err != nil {
			m.Close()
			return nil, "", err
		}
	}
	n := bytes.IndexByte(name[:], 0)
	if n < 0 {
		n = len(name)
	}
	return m, string(name[:n]), nil
}

// bootID derives the boot identity from kern.boottime.
func bootID() (string, error) {
	tv, err := syscall.Sysctl("kern.boottime")
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(tv))
	return hex.EncodeToString(sum[:8]), nil
}

// procStart is pid's start time from kern.proc.pid.<pid> (kinfo_proc,
// whose first field is p_starttime), so a reused pid reads differently;
// ok is false when no such process exists.
func procStart(pid int) (string, bool) {
	mib := [4]int32{1, 14, 1, int32(pid)} // CTL_KERN, KERN_PROC, KERN_PROC_PID
	var buf [1024]byte
	n := uintptr(len(buf))
	_, _, e := syscall.Syscall6(syscall.SYS___SYSCTL, uintptr(unsafe.Pointer(&mib[0])), uintptr(len(mib)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)), 0, 0)
	if e != 0 || n < 16 {
		return "", false
	}
	sec := binary.LittleEndian.Uint64(buf[0:8])
	usec := binary.LittleEndian.Uint32(buf[8:12])
	return strconv.FormatUint(sec, 10) + "." + strconv.FormatUint(uint64(usec), 10), true
}

// metaVersion identifies a large regular file from its stat metadata without
// reading its bytes. Including ctime catches in-place same-size overwrites
// even when mtime is restored.
func metaVersion(fi fs.FileInfo) string {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st != nil {
		return fmt.Sprintf("m:%d:%d:%d:%d:%d",
			st.Dev, st.Ino, fi.Size(), fi.ModTime().UnixNano(), st.Ctimespec.Nano())
	}
	return fmt.Sprintf("m:%d:%d", fi.Size(), fi.ModTime().UnixNano())
}
