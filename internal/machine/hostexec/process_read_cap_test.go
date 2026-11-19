//go:build darwin || linux

package hostexec_test

import (
	"strconv"
	"testing"

	"github.com/mochyai/mochy/internal/machine/hostexec"
)

// A process.read, like an fs.read, returns at most one chunk's worth however
// much the caller asks for, so its base64 reply fits one frame; the caller
// reads on from Next. Joining the replies is the execenv contract's case
// LargeOutputReadsInPieces.
func TestProcessReadIsCappedToOneChunk(t *testing.T) {
	const size = 400 << 10
	const chunk = 128 << 10
	h := newHost(t, t.TempDir(), "boot-1")
	w, _ := h.world()
	h.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: "big",
		Script: "yes 0123456789abcdef | head -c " + strconv.Itoa(size)}, nil)
	// Ended, so the whole output is there to be returned in one reply.
	var done hostexec.ProcWaitRes
	h.ok(hostexec.OpProcessWait, hostexec.ProcWaitReq{World: w, Key: "big", WaitMS: 10000}, &done)
	if done.Exit == nil {
		t.Fatal("the command did not end")
	}

	var res hostexec.ProcReadRes
	h.ok(hostexec.OpProcessRead, hostexec.ProcReadReq{World: w, Key: "big", Max: 8 << 20}, &res)
	if len(res.Data) != chunk || res.Next != chunk {
		t.Fatalf("one read of the %d bytes returned %d bytes, Next %d, want one chunk of %d", size, len(res.Data), res.Next, chunk)
	}
}
