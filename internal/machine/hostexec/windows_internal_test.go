//go:build windows

package hostexec

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/mochyai/mochy/internal/testkit"
)

func TestWindowsTypedNewlines(t *testing.T) {
	for in, want := range map[string]string{"a\nb": "a\rb", "a\r\nb\r\n": "a\rb\r", "a\rb": "a\rb", "\x03": "\x03"} {
		if got := enterAsCR.Replace(in); got != want {
			t.Errorf("enterAsCR(%q) = %q, want %q", in, got, want)
		}
	}
}

// cmd.exe takes the script verbatim; other argv is quoted by os/exec.
func TestWindowsCmdCommandLine(t *testing.T) {
	argv := scriptArgv(`C:\Windows\System32\cmd.exe`, `echo "a b" & dir`)
	if got, want := cmdLine(argv), `C:\Windows\System32\cmd.exe /d /s /c "echo "a b" & dir"`; got != want {
		t.Fatalf("cmdLine = %s, want %s", got, want)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	detach(cmd)
	if cmd.SysProcAttr.CmdLine == "" || cmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatalf("detach lost the command line or the flags: %+v", cmd.SysProcAttr)
	}
	if got := cmdLine([]string{"pwsh", "-Command", "x"}); got != "" {
		t.Fatalf("cmdLine of PowerShell = %q, want os/exec's quoting", got)
	}
	if got := scriptArgv(`C:\Program Files\Git\bin\bash.exe`, "echo"); len(got) != 3 || got[1] != "-c" {
		t.Fatalf("a POSIX shell on Windows runs without -l: %q", got)
	}
}

// Port of 910e189 TestWindowsAbsPaths: a path rooted without a drive is on
// the root's drive, a drive path is used as given.
func TestWindowsResolveIn(t *testing.T) {
	for in, want := range map[string]string{
		"a/b.txt":       `C:\w\a\b.txt`,
		`src\lib`:       `C:\w\src\lib`,
		"/tmp/x":        `C:\tmp\x`,
		`D:\data\y`:     `D:\data\y`,
		`D:\data\`:      `D:\data`,
		"C:/w/../z":     `C:\z`,
		`\\srv\share\f`: `\\srv\share\f`,
		"..":            `C:\`,
		"C:":            `C:\`,
		"D:":            `D:\`,
	} {
		if got := resolveIn(`C:\w`, in); got != want {
			t.Errorf("resolveIn(%q) = %q, want %q", in, got, want)
		}
	}
}

// A command name resolves through PATHEXT, as Windows does.
func TestWindowsLookPath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tool.cmd"), []byte("@echo tool\r\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := []string{"Path=" + dir, "PATHEXT=.COM;.EXE;.BAT;.CMD"}
	if got, err := lookPath("tool", env, `C:\`); err != nil || !strings.EqualFold(got, filepath.Join(dir, "tool.cmd")) {
		t.Fatalf("lookPath(tool) = %q, %v", got, err)
	}
	if got, err := lookPath(`.\tool`, nil, dir); err != nil || !strings.EqualFold(got, filepath.Join(dir, "tool.cmd")) {
		t.Fatalf(`lookPath(.\tool) = %q, %v`, got, err)
	}
	if _, err := lookPath("absent-tool", env, dir); err == nil {
		t.Fatal("lookPath found a missing tool")
	}
	sub := filepath.Join(dir, "sub", "bin")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	relWant := filepath.Join(sub, "reltool.cmd")
	if err := os.WriteFile(relWant, []byte("@echo rel\r\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	relEnv := []string{`Path=bin;C:\Windows\System32`, "PATHEXT=.COM;.EXE;.BAT;.CMD"}
	if got, err := lookPath("reltool", relEnv, filepath.Join(dir, "sub")); err != nil || !strings.EqualFold(got, relWant) {
		t.Fatalf("lookPath(reltool) = %q, %v; want %q", got, err, relWant)
	}
	if _, err := lookPath("reltool", relEnv, dir); err == nil {
		t.Fatal("lookPath resolved relative Path outside the command's dir")
	}
}

func TestWindowsProcStart(t *testing.T) {
	a, ok := procStart(os.Getpid())
	if !ok || a == "" {
		t.Fatalf("own start = %q %v", a, ok)
	}
	if b, _ := procStart(os.Getpid()); b != a {
		t.Fatalf("start changed: %q then %q", a, b)
	}
	if _, ok := procStart(1 << 30); ok {
		t.Fatal("a pid that cannot exist has a start time")
	}
}

// A release removes a record whose out a dying command still holds, as on
// Unix; out is still created only once.
func TestWindowsOutRemovableWhileHeld(t *testing.T) {
	rec := filepath.Join(t.TempDir(), "rec")
	if err := os.Mkdir(rec, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(rec, "out")
	out, err := createOut(path)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if _, err := out.WriteString("line\n"); err != nil {
		t.Fatal(err)
	}
	if again, err := createOut(path); !errors.Is(err, fs.ErrExist) {
		if again != nil {
			again.Close()
		}
		t.Fatalf("second createOut: %v, want it to exist", err)
	}
	if err := os.RemoveAll(rec); err != nil {
		t.Fatalf("remove the record while out is held: %v", err)
	}
	if _, err := os.Lstat(rec); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("record still there: %v", err)
	}
}

// A shim killed before it seals takes its command with it (its job closes),
// and the record reads Lost, as a shim gone without sealing does on Unix.
func TestWindowsKilledShimIsLost(t *testing.T) {
	x, err := New(Config{Dir: t.TempDir(), BootID: "boot", Shell: os.Getenv("ComSpec")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Close)
	res, err := x.ensure(EnsureReq{Key: "w", Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	world := World{Key: "w", Inc: res.Inc}
	if err := x.start(StartReq{World: world, Key: "k", Script: "ping -n 100 127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	w, err := x.lookup(world)
	if err != nil {
		t.Fatal(err)
	}
	rec := x.recDir(w, "k")
	m, ok := readMeta(rec)
	if !ok || !m.shimAlive() || !m.owns() {
		t.Fatalf("meta %+v, %v; want a running shim and command", m, ok)
	}
	m.killShim()
	x.pmu.Lock()
	l := x.live[rec]
	x.pmu.Unlock()
	<-l.done
	testkit.Eventually(t, "the command to die with its killed shim", testkit.Patience, func() bool { return !m.owns() })
	x.pmu.Lock()
	xr, sealed, err := x.state(rec)
	x.pmu.Unlock()
	if err != nil || !sealed || !xr.Lost {
		t.Fatalf("state = %+v %v %v, want Lost", xr, sealed, err)
	}
}
