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
			x.Attach(1, proto.Current, h.sink.send)
			w, _ := h.world()
			h.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: "p",
				Argv: []string{"sh", "-c", `echo "[${LANG-}][${LC_ALL-}]"`}}, nil)
			if out, e := h.readOut(w, "p"); out != c.want || e.Code != 0 {
				t.Fatalf("output %q %+v, want %q", out, e, c.want)
			}
		})
	}
}

// A Script runs in a non-login shell: it does not re-read login profiles on
// every command, and instead sees the login PATH captured once via LoginEnv.
func TestScriptDoesNotReadProfileAndSeesLoginEnv(t *testing.T) {
	shells := []string{"/bin/sh"}
	for _, cand := range []string{"/bin/bash", "/bin/zsh"} {
		if _, err := os.Stat(cand); err == nil {
			shells = append(shells, cand)
		}
	}
	for _, sh := range shells {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			home := t.TempDir()
			bin := filepath.Join(home, "bin")
			marker := filepath.Join(home, "profile-ran")
			if err := os.Mkdir(bin, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "only-on-login-path"), []byte("#!/bin/sh\necho found\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			profile := `PATH="` + bin + `:$PATH"; export PATH; echo ran >> "` + marker + `"` + "\n"
			for _, name := range []string{".profile", ".bash_profile", ".zprofile"} {
				if err := os.WriteFile(filepath.Join(home, name), []byte(profile), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			// Capture login env once through a real login shell using that HOME.
			base := []string{"HOME=" + home, "ZDOTDIR=" + home, "PATH=" + os.Getenv("PATH")}
			captured, err := hostexec.LoginEnv(t.Context(), sh, base)
			if err != nil {
				t.Fatalf("LoginEnv(%s): %v", sh, err)
			}
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("LoginEnv(%s) did not run login profile: %v", sh, err)
			}
			// Clear the marker created by the one-time capture; subsequent scripts
			// must not trigger the login profile again.
			if err := os.Remove(marker); err != nil {
				t.Fatal(err)
			}

			dir := t.TempDir()
			x, err := hostexec.New(hostexec.Config{Dir: dir, BootID: "boot", Shell: sh, Env: captured})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(x.Close)
			h := &host{t: t, x: x, sink: newSink(), dir: dir}
			x.Attach(1, proto.Current, h.sink.send)
			w, _ := h.world()

			req := hostexec.StartReq{World: w, Key: "s", Script: "only-on-login-path"}
			h.ok(hostexec.OpProcessStart, req, nil)
			if out, e := h.readOut(w, "s"); out != "found\n" || e.Code != 0 {
				t.Fatalf("script with LoginEnv(%s) = %q %+v", sh, out, e)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("login profile ran during %s script execution: stat err = %v", sh, err)
			}
			both := hostexec.StartReq{World: w, Key: "b", Script: "true", Argv: []string{"true"}}
			if got := h.refused(hostexec.OpProcessStart, both); got != hostexec.CodeInvalid {
				t.Fatalf("argv and script = %q", got)
			}
		})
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
	x.Attach(1, proto.Current, h.sink.send)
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
