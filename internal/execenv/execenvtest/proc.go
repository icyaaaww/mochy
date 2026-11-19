package execenvtest

import (
	"bytes"
	"context"
	"runtime"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/testkit"
)

// sh is a POSIX shell script run by sh in the world root, with the world's
// environment. On Windows the script goes on stdin: Git for Windows' sh
// rebuilds its argv from the Windows command line, and that undoes quotes
// and globs.
func sh(script string) execenv.Cmd {
	if runtime.GOOS == "windows" {
		return execenv.Cmd{Argv: []string{"sh", "-s"}, Stdin: []byte(script)}
	}
	return execenv.Cmd{Argv: []string{"sh", "-c", script}}
}

func start(t *testing.T, w execenv.World, script string) execenv.StartKey {
	t.Helper()
	key := execenv.StartKey(uniq("k-"))
	must(t, "Start", w.Process().Start(testCtx(t), key, sh(script)))
	return key
}

// readAll reads key from off until a chunk carries Exit.
func readAll(t *testing.T, w execenv.World, key execenv.StartKey, off int64) ([]byte, execenv.Exit) {
	t.Helper()
	var out []byte
	for {
		c, err := w.Process().Read(testCtx(t), key, off, 4096)
		must(t, "Read", err)
		if c.Next != off+int64(len(c.Data)) {
			t.Fatalf("Read at %d: Next = %d with %d bytes", off, c.Next, len(c.Data))
		}
		out = append(out, c.Data...)
		off = c.Next
		if c.Exit != nil {
			return out, *c.Exit
		}
	}
}

// run starts script and returns its whole output and exit.
func run(t *testing.T, w execenv.World, script string) (string, execenv.Exit) {
	t.Helper()
	out, exit := readAll(t, w, start(t, w, script), 0)
	return string(out), exit
}

// readFile reads a world file through FS; ok is false when it is missing.
func readFile(t *testing.T, w execenv.World, path string) (string, bool) {
	t.Helper()
	ctx := testCtx(t)
	tg, err := w.FS().Resolve(ctx, path)
	must(t, "Resolve "+path, err)
	var buf bytes.Buffer
	for off := int64(0); ; {
		b, _, err := w.FS().Read(ctx, tg, off, 64<<10)
		if err != nil {
			return "", false
		}
		buf.Write(b)
		off += int64(len(b))
		if len(b) == 0 {
			return buf.String(), true
		}
	}
}

func writeFile(t *testing.T, w execenv.World, path, content string) execenv.Version {
	t.Helper()
	ctx := testCtx(t)
	tg, err := w.FS().Resolve(ctx, path)
	must(t, "Resolve "+path, err)
	v, err := w.FS().Write(ctx, tg, []byte(content), execenv.Any())
	must(t, "Write "+path, err)
	return v
}

// waitFile waits until path exists and returns its trimmed content.
func waitFile(t *testing.T, w execenv.World, path string) string {
	t.Helper()
	var s string
	testkit.Eventually(t, path, testkit.Patience, func() bool {
		c, ok := readFile(t, w, path)
		s = strings.TrimSpace(c)
		return ok && s != ""
	})
	return s
}

// alive reports whether pid runs in the world, judged from inside it; a
// zombie counts as gone. kill -0 says whether the pid exists, its state
// (from /proc, or from ps where there is none, as on macOS) whether it is
// a zombie. Both are first tried on the checking shell itself, and any
// answer but alive or gone fails the test, so a world where the check
// cannot work never reads as one where the process ended.
func alive(t *testing.T, w execenv.World, pid string) bool {
	t.Helper()
	if pid == "" || strings.Trim(pid, "0123456789") != "" {
		t.Fatalf("pid %q is not a number", pid)
	}
	out, e := run(t, w, "p="+pid+aliveScript)
	switch strings.TrimSpace(out) {
	case "alive":
		return true
	case "gone":
		return false
	}
	t.Fatalf("cannot tell whether process %s runs: output %q, exit %+v", pid, out, e)
	return false
}

const aliveScript = `
if { read -r s < /proc/$$/stat; } 2>/dev/null; then
  st() { { read -r s < "/proc/$1/stat"; } 2>/dev/null || return; set -- ${s##*) }; echo "$1"; }
else
  st() { set -- $(ps -o stat= -p "$1" 2>/dev/null); echo "$1"; }
fi
case $(st $$) in ''|Z*|X*) echo "no process state for the checking shell"; exit;; esac
kill -0 $$ || { echo "kill -0 fails on the checking shell"; exit; }
kill -0 $p 2>/dev/null || { echo gone; exit; }
case $(st $p) in
Z*|X*) echo gone ;;
'') if kill -0 $p 2>/dev/null; then echo "pid $p exists but has no state"; else echo gone; fi ;;
*) echo alive ;;
esac
`

func waitExit(t *testing.T, w execenv.World, key execenv.StartKey) execenv.Exit {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	e, err := w.Process().Wait(ctx, key)
	must(t, "Wait", err)
	return e
}
