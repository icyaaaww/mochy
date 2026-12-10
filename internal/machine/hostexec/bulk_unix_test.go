//go:build darwin || linux

package hostexec_test

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/mochyai/mochy/internal/machine/hostexec"
)

func TestFSPutDoesNotBlockOnFIFO(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()

	fifoPath := filepath.Join(root, "pipe")
	if err := syscall.Mkfifo(fifoPath, 0o644); err != nil {
		t.Fatal(err)
	}

	// Without a reader, O_NONBLOCK prevents openRegularFile from hanging and
	// refuses the FIFO with CodeInvalid.
	if code := h.putRefused(hostexec.FSPutHead{
		World: w,
		Root:  ".",
		Segs:  []hostexec.FSPutSeg{{Path: "pipe", Off: 0, Len: 4}},
	}, []byte("data")); code != hostexec.CodeInvalid {
		t.Fatalf("fs.put on fifo without reader = %q, want %q", code, hostexec.CodeInvalid)
	}

	// Even with a reader holding the FIFO open, fs.put refuses it before writing.
	reader, err := os.OpenFile(fifoPath, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if code := h.putRefused(hostexec.FSPutHead{
		World: w,
		Root:  ".",
		Segs:  []hostexec.FSPutSeg{{Path: "pipe", Off: 0, Len: 14}},
	}, []byte("must-not-write")); code != hostexec.CodeInvalid {
		t.Fatalf("fs.put on fifo with reader = %q, want %q", code, hostexec.CodeInvalid)
	}
	var peek [16]byte
	if n, err := reader.Read(peek[:]); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("fifo reader saw (%d, %v), want (0, EOF)", n, err)
	}

	// Non-regular device path is also refused with CodeInvalid.
	if code := h.putRefused(hostexec.FSPutHead{
		World: w,
		Root:  ".",
		Segs:  []hostexec.FSPutSeg{{Path: "/dev/null", Off: 0, Len: 1}},
	}, []byte("x")); code != hostexec.CodeInvalid {
		t.Fatalf("fs.put on /dev/null = %q, want %q", code, hostexec.CodeInvalid)
	}

	// Regular writes succeed immediately afterwards (fmu was released).
	h.putOK(hostexec.FSPutHead{
		World: w,
		Root:  ".",
		Segs:  []hostexec.FSPutSeg{{Path: "after.txt", Off: 0, Len: 2}},
	}, []byte("ok"))
}
