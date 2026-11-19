//go:build darwin || linux

package hostexec_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/machine/hostexec"
	"github.com/mochyai/mochy/internal/machine/proto"
)

// After 910e189 cmd/mochy/process_test.go TestProcess_StartsInWorkDirWithPlainEnv:
// a command starts in the root with the user's environment and the
// non-interactive defaults; the request's Env wins.
func TestProcessEnv(t *testing.T) {
	t.Setenv("HOSTEXEC_TEST_USER_VAR", "mine")
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()
	h.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: "p", Env: []string{"GIT_PAGER=less"},
		Argv: []string{"sh", "-c", `pwd; echo "$TERM $NO_COLOR $PAGER $GIT_PAGER $GH_PAGER $HOSTEXEC_TEST_USER_VAR"`}}, nil)
	out, e := h.readOut(w, "p")
	real, _ := filepath.EvalSymlinks(root)
	if want := real + "\ndumb 1 cat less cat mine\n"; out != want || e.Code != 0 {
		t.Fatalf("output %q, want %q", out, want)
	}
}

// The locale is the user's: the old client set no LANG or LC_ALL, so a
// command answers in the user's language, and a user without a LANG
// gets none.
func TestProcessEnvKeepsUserLocale(t *testing.T) {
	for _, c := range []struct {
		name, lang, want string
	}{
		{"user's LANG", "de_DE.UTF-8", "[de_DE.UTF-8][]\n"},
		{"no LANG", "", "[][]\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			env := []string{"PATH=" + os.Getenv("PATH")}
			if c.lang != "" {
				env = append(env, "LANG="+c.lang)
			}
			x, err := hostexec.New(hostexec.Config{Dir: dir, BootID: "boot", Shell: "/bin/sh", Env: env})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(x.Close)
			h := &host{t: t, x: x, sink: newSink(), dir: dir}
			x.Attach(1, h.sink.send)
			w, _ := h.world()
			h.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: "p",
				Argv: []string{"sh", "-c", `echo "[${LANG-}][${LC_ALL-}]"`}}, nil)
			if out, e := h.readOut(w, "p"); out != c.want || e.Code != 0 {
				t.Fatalf("output %q %+v, want %q", out, e, c.want)
			}
		})
	}
}

// A Script runs in the user's shell as a login shell, so it sees the PATH
// the user's profile sets (910e189 cmd/mochy/shell_unix.go:17-20).
func TestScriptRunsInLoginShell(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, _ := h.world()
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	_ = os.Mkdir(bin, 0o755)
	_ = os.WriteFile(filepath.Join(bin, "only-on-login-path"), []byte("#!/bin/sh\necho found\n"), 0o755)
	_ = os.WriteFile(filepath.Join(home, ".profile"), []byte(`PATH="`+bin+`:$PATH"; export PATH`+"\n"), 0o644)
	req := hostexec.StartReq{World: w, Key: "s", Script: "only-on-login-path", Env: []string{"HOME=" + home}}
	h.ok(hostexec.OpProcessStart, req, nil)
	if out, e := h.readOut(w, "s"); out != "found\n" || e.Code != 0 {
		t.Fatalf("login shell = %q %+v", out, e)
	}
	both := hostexec.StartReq{World: w, Key: "b", Script: "true", Argv: []string{"true"}}
	if got := h.refused(hostexec.OpProcessStart, both); got != hostexec.CodeInvalid {
		t.Fatalf("argv and script = %q", got)
	}
}

// Config.Env replaces this process's environment as the base: a host that
// holds its own secrets passes the user's environment without them.
func TestConfigEnvIsTheBase(t *testing.T) {
	t.Setenv("HOSTEXEC_TEST_HOST_SECRET", "leak")
	dir := t.TempDir()
	x, err := hostexec.New(hostexec.Config{Dir: dir, BootID: "boot", Shell: "/bin/sh", Env: []string{"HOSTEXEC_TEST_USER_VAR=mine", "PATH=" + os.Getenv("PATH")}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Close)
	h := &host{t: t, x: x, sink: newSink(), dir: dir}
	x.Attach(1, h.sink.send)
	w, _ := h.world()
	h.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: "p",
		Argv: []string{"sh", "-c", `echo "[$HOSTEXEC_TEST_HOST_SECRET] $HOSTEXEC_TEST_USER_VAR"`}}, nil)
	if out, e := h.readOut(w, "p"); out != "[] mine\n" || e.Code != 0 {
		t.Fatalf("output %q %+v", out, e)
	}
}

func TestRelativePathExecutesInCommandDir(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()
	bin := filepath.Join(root, "sub", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "reltool"), []byte("#!/bin/sh\necho ran-reltool\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	end, res := h.exec(hostexec.ExecReq{World: w, Argv: []string{"reltool"}, Dir: "sub", Env: []string{"PATH=bin"}}, 10*time.Second)
	if end.Outcome != proto.OutcomeCompleted || res.Exit.Code != 0 || string(res.Output) != "ran-reltool\n" {
		t.Fatalf("exec.run: end=%+v res=%+v output=%q", end, res, res.Output)
	}
	h.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: "rel", Argv: []string{"reltool"}, Dir: "sub", Env: []string{"PATH=bin"}}, nil)
	if out, e := h.readOut(w, "rel"); out != "ran-reltool\n" || e.Code != 0 {
		t.Fatalf("process.start: output=%q exit=%+v", out, e)
	}
}
