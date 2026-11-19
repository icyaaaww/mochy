//go:build darwin || linux

package hostexec_test

import (
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/machine/hostexec"
)

// An Executor that restarts on the same boot reads a command it did not
// start to the end: its output stays continuous and its exit code is the
// command's own, which the shim sealed (old docs-3#81; graceful-release
// design §6).
func TestRestartKeepsExitCodeAndOutput(t *testing.T) {
	dir := t.TempDir()
	first := newHost(t, dir, "boot-1")
	w, _ := first.world()
	first.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: "k",
		Argv: []string{"sh", "-c", "for i in 1 2 3 4 5; do echo $i; sleep 0.1; done; exit 7"}}, nil)
	first.x.Close()
	next := newHost(t, dir, "boot-1")
	if out, e := next.readOut(w, "k"); out != "1\n2\n3\n4\n5\n" || e.Code != 7 || e.Lost {
		t.Fatalf("after restart = %q %+v, want all lines and exit 7", out, e)
	}
}

// A terminal outlives the Executor that started it: input written after
// a restart still reaches it.
func TestRestartKeepsTerminal(t *testing.T) {
	dir := t.TempDir()
	first := newHost(t, dir, "boot-1")
	w, _ := first.world()
	first.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: "t", TTY: true,
		Argv: []string{"sh", "-c", `[ -t 0 ] && echo tty; read -r name; echo "hello $name"`}}, nil)
	first.x.Close()
	next := newHost(t, dir, "boot-1")
	next.ok(hostexec.OpProcessInput, hostexec.InputReq{World: w, Key: "t", Data: []byte("bob\n")}, nil)
	out, e := next.readOut(w, "t")
	if !strings.Contains(out, "tty") || !strings.Contains(out, "hello bob") || e.Code != 0 {
		t.Fatalf("terminal after restart = %q %+v", out, e)
	}
	// Input to an ended session is dropped.
	next.ok(hostexec.OpProcessInput, hostexec.InputReq{World: w, Key: "t", Data: []byte("x")}, nil)
}

// Port of 910e189 cmd/mochy TestProcess_WriteNeedsTerminal: a command
// without a terminal takes no input.
func TestInputNeedsTerminal(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, _ := h.world()
	h.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: "p", Argv: []string{"sleep", "100"}}, nil)
	t.Cleanup(func() { h.ok(hostexec.OpProcessKill, hostexec.KillReq{World: w, Key: "p", GraceMS: 100}, nil) })
	if got := h.refused(hostexec.OpProcessInput, hostexec.InputReq{World: w, Key: "p", Data: []byte("x\n")}); got != hostexec.CodeNoStdin {
		t.Fatalf("pipe input = %q, want %q", got, hostexec.CodeNoStdin)
	}
}

// Port of 910e189 cmd/mochy TestProcess_InterruptStopsTheGroup: interrupt
// is SIGINT to the group.
func TestInterruptStopsTheGroup(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, _ := h.world()
	// Builtins only: SIGINT landing between a child's fork and exec is lost,
	// and the shell then waits the child out.
	h.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: "p", Argv: []string{"sh", "-c", "echo ready; while :; do :; done"}}, nil)
	var res hostexec.ProcReadRes
	h.ok(hostexec.OpProcessRead, hostexec.ProcReadReq{World: w, Key: "p", Max: 64, WaitMS: 5000}, &res)
	h.ok(hostexec.OpProcessInterrupt, hostexec.KeyReq{World: w, Key: "p"}, nil)
	if _, e := h.readOut(w, "p"); e.Signal != "INT" {
		t.Fatalf("exit after interrupt = %+v", e)
	}
	// An exited process takes the interrupt as a no-op.
	h.ok(hostexec.OpProcessInterrupt, hostexec.KeyReq{World: w, Key: "p"}, nil)
}

// Port of 910e189 cmd/mochy TestContract_ProcessShellOverride: Shell runs
// the script in that shell.
func TestShellOverride(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	h := newHost(t, t.TempDir(), "boot")
	w, _ := h.world()
	h.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: "b", Script: `echo "${BASH_VERSION:+bash}"`, Shell: bash}, nil)
	if out, e := h.readOut(w, "b"); out != "bash\n" || e.Code != 0 {
		t.Fatalf("bash = %q %+v", out, e)
	}
}

// A command that cannot start is sealed 127 with the reason as output.
func TestStartFailureSeals127(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, _ := h.world()
	h.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: "x", Argv: []string{"no-such-command-xyz"}}, nil)
	if out, e := h.readOut(w, "x"); e.Code != 127 || !strings.Contains(out, "no-such-command-xyz") {
		t.Fatalf("start failure = %q %+v", out, e)
	}
	start := time.Now()
	h.ok(hostexec.OpProcessKill, hostexec.KillReq{World: w, Key: "x", GraceMS: 100}, nil)
	if time.Since(start) > 2*time.Second {
		t.Fatal("kill of a never started process waited")
	}
}
