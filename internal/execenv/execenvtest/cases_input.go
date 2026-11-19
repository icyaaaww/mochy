package execenvtest

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/execenv"
)

var inputCases = []testCase{
	{"TerminalInput", testTerminalInput},
	{"PipeStdinClosedAndInterrupt", testPipeStdinClosedAndInterrupt},
	{"ShellOverride", testShellOverride},
	{"NonInteractiveEnv", testNonInteractiveEnv},
}

// Port of 910e189 TestContract_ProcessTerminalInput: a TTY process is on a
// terminal and Write types on it; input after its exit is dropped.
func testTerminalInput(t *testing.T, s Subject) {
	ctx := testCtx(t)
	w := ensure(t, s).w
	key := execenv.StartKey(uniq("k-"))
	c := execenv.Cmd{Argv: []string{"sh", "-c", `[ -t 0 ] && echo tty; read -r name; echo "hello $name"`}, TTY: true}
	must(t, "Start", w.Process().Start(ctx, key, c))
	must(t, "Write", w.Process().Write(ctx, key, []byte("bob\n")))
	out, e := readAll(t, w, key, 0)
	if !strings.Contains(string(out), "tty") || !strings.Contains(string(out), "hello bob") || e.Code != 0 {
		t.Fatalf("output %q exit %+v", out, e)
	}
	must(t, "Write after exit", w.Process().Write(ctx, key, []byte("x")))
}

// Port of 910e189 TestContract_ProcessPipeStdinClosedAndInterrupt: a
// process without a terminal takes no input, and Interrupt is SIGINT to
// its group.
func testPipeStdinClosedAndInterrupt(t *testing.T, s Subject) {
	ctx := testCtx(t)
	w := ensure(t, s).w
	// Builtins only: SIGINT landing between a child's fork and exec is lost,
	// and the shell then waits the child out.
	key := start(t, w, "echo ready; while :; do :; done")
	wantErr(t, "pipe Write", w.Process().Write(ctx, key, []byte("x")), execenv.ErrStdinClosed)
	readSome(t, w, key, 0)
	must(t, "Interrupt", w.Process().Interrupt(ctx, key))
	e := waitExit(t, w, key)
	t.Logf("exit after Interrupt: %+v", e)
	s.NotApplicable.Has(t, "Signals", e.Signal == "INT")
	must(t, "Interrupt after exit", w.Process().Interrupt(ctx, key))
	_, err := w.Process().Read(ctx, execenv.StartKey(uniq("none-")), 0, 1)
	wantErr(t, "Read unknown", err, execenv.ErrNotFound)
}

// Port of 910e189 TestContract_ProcessShellOverride: Shell runs Script in
// that shell instead of the world's.
func testShellOverride(t *testing.T, s Subject) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	ctx := testCtx(t)
	w := ensure(t, s).w
	key := execenv.StartKey(uniq("k-"))
	must(t, "Start", w.Process().Start(ctx, key, execenv.Cmd{Script: `echo "${BASH_VERSION:+bash}"`, Shell: "bash"}))
	if out, e := readAll(t, w, key, 0); string(out) != "bash\n" || e.Code != 0 {
		t.Fatalf("output %q exit %+v", out, e)
	}
}

// Port of 910e189 TestProcessPipeSetsNonInteractiveEnv (code:platform#70,
// memory-2#55): commands run as if no human sat at a terminal.
func testNonInteractiveEnv(t *testing.T, s Subject) {
	w := ensure(t, s).w
	out, e := run(t, w, `echo "$TERM $NO_COLOR $PAGER $GIT_PAGER $GH_PAGER"`)
	if out != "dumb 1 cat cat cat\n" || e.Code != 0 {
		t.Fatalf("env %q exit %+v", out, e)
	}
}
