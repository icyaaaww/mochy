//go:build windows

package hostexec

import (
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Unsized terminals get the size docker hosts use (910e189
// cmd/mochy/pty_windows.go:16-18).
const defaultRows, defaultCols = 50, 200

// term is the terminal side of a pseudoconsole.
type term struct {
	out     *os.File
	in      *os.File
	console windows.Handle
	once    sync.Once
}

// write types b. The console takes Enter as CR, so a newline becomes one.
func (t *term) write(b []byte) (int, error) {
	if _, err := io.WriteString(t.in, enterAsCR.Replace(string(b))); err != nil {
		return 0, err
	}
	return len(b), nil
}

// enterAsCR turns newlines, LF or CRLF, into the CR Enter types.
var enterAsCR = strings.NewReplacer("\r\n", "\r", "\n", "\r")

func (t *term) resize(rows, cols uint16) error {
	return windows.ResizePseudoConsole(t.console, windows.Coord{X: int16(cols), Y: int16(rows)})
}

// hangup closes the console once its command exits, which flushes its
// output and then ends it: a pseudoconsole, unlike a terminal, stays open
// after its command, and its output with it.
func (t *term) hangup() {
	t.once.Do(func() { windows.ClosePseudoConsole(t.console) })
}

// startOnConsole runs cmd on a new pseudoconsole of rows x cols, in a job
// of its own. os/exec cannot attach a process to a pseudoconsole, so the
// process is created here (910e189 cmd/mochy/pty_windows.go).
func startOnConsole(cmd *exec.Cmd, rows, cols uint16) (*child, *term, error) {
	if rows == 0 || cols == 0 {
		rows, cols = defaultRows, defaultCols
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		_, _ = inR.Close(), inW.Close()
		return nil, nil, err
	}
	// The console holds its own copies of its pipe ends once a process is
	// attached; ours would keep the output from ever ending.
	defer func() { _, _ = inR.Close(), outW.Close() }()
	var console windows.Handle
	err = windows.CreatePseudoConsole(windows.Coord{X: int16(cols), Y: int16(rows)}, windows.Handle(inR.Fd()), windows.Handle(outW.Fd()), 0, &console)
	if err != nil {
		_, _ = outR.Close(), inW.Close()
		return nil, nil, err
	}
	t := &term{out: outR, in: inW, console: console}
	c, err := spawnOnConsole(cmd, console)
	if err != nil {
		t.hangup()
		_, _ = outR.Close(), inW.Close()
		return nil, nil, err
	}
	return c, t, nil
}

// spawnOnConsole creates cmd's process attached to console, suspended
// until it has joined its job.
func spawnOnConsole(cmd *exec.Cmd, console windows.Handle) (*child, error) {
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, err
	}
	defer attrs.Delete()
	// The attribute's value is the console handle itself, not a pointer to it.
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&console)), unsafe.Sizeof(console)); err != nil {
		return nil, err
	}
	si := &windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(*si))
	// Invalid standard handles keep the shim's own from taking the
	// console's place.
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdInput, si.StdOutput, si.StdErr = windows.InvalidHandle, windows.InvalidHandle, windows.InvalidHandle
	app, err := windows.UTF16PtrFromString(cmd.Path)
	if err != nil {
		return nil, err
	}
	line := cmdLine(cmd.Args)
	if line == "" {
		line = windows.ComposeCommandLine(cmd.Args)
	}
	cl, err := windows.UTF16PtrFromString(line)
	if err != nil {
		return nil, err
	}
	env, err := envBlock(cmd.Environ())
	if err != nil {
		return nil, err
	}
	var dir *uint16
	if cmd.Dir != "" {
		if dir, err = windows.UTF16PtrFromString(cmd.Dir); err != nil {
			return nil, err
		}
	}
	var pi windows.ProcessInformation
	err = windows.CreateProcess(app, cl, nil, nil, false,
		windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT|windows.CREATE_SUSPENDED, env, dir, &si.StartupInfo, &pi)
	if err != nil {
		return nil, &os.PathError{Op: "start", Path: cmd.Path, Err: err}
	}
	defer windows.CloseHandle(pi.Thread)
	// pi.Process keeps the pid from being reused until FindProcess has it.
	defer windows.CloseHandle(pi.Process)
	job, start, err := adopt(int(pi.ProcessId), true)
	if err == nil {
		_, err = windows.ResumeThread(pi.Thread)
	}
	var proc *os.Process
	if err == nil {
		proc, err = os.FindProcess(int(pi.ProcessId))
	}
	if err != nil {
		if job != 0 {
			_ = windows.CloseHandle(job)
		}
		_ = windows.TerminateProcess(pi.Process, killCode)
		return nil, err
	}
	return &child{proc: proc, job: job, start: start}, nil
}

// envBlock encodes env as CreateProcess takes it: NUL-terminated entries,
// then a final NUL.
func envBlock(env []string) (*uint16, error) {
	var block []uint16
	for _, kv := range env {
		u, err := windows.UTF16FromString(kv)
		if err != nil {
			return nil, err
		}
		block = append(block, u...)
	}
	if len(block) == 0 {
		block = append(block, 0)
	}
	block = append(block, 0)
	return &block[0], nil
}
