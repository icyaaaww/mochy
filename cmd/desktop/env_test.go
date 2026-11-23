//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The local machine runs in the desktop server's process, so its commands
// must not see the server's own MOCHY_* variables (root key, launch token,
// channel keys); everything else of the user's environment stays.
func TestUserEnvDropsHostVariables(t *testing.T) {
	in := []string{"PATH=/bin", "MOCHY_ROOT_KEY=k", "MOCHY_CHANNEL_KEY_A=s", "MOCHY_LAUNCH_TOKEN=t", "HOME=/h", "XMOCHY_=x"}
	if got, want := userEnv(in), []string{"PATH=/bin", "HOME=/h", "XMOCHY_=x"}; !slices.Equal(got, want) {
		t.Fatalf("userEnv = %v, want %v", got, want)
	}
}

// overlay sets the login shell's variables over the process's: a variable
// the shell changes keeps its place, a new one follows, and the probing
// shell's own state (PWD, OLDPWD, SHLVL, _) is not carried over.
func TestOverlay(t *testing.T) {
	base := []string{"PATH=/usr/bin", "HOME=/h", "PWD=/app"}
	over := []string{"PATH=/opt/homebrew/bin:/usr/bin", "PWD=/h", "OLDPWD=/x", "SHLVL=2", "_=/usr/bin/env", "NVM_DIR=/h/.nvm"}
	want := []string{"PATH=/opt/homebrew/bin:/usr/bin", "HOME=/h", "PWD=/app", "NVM_DIR=/h/.nvm"}
	if got := overlay(base, over); !slices.Equal(got, want) {
		t.Fatalf("overlay = %v, want %v", got, want)
	}
	if got := overlay(base, nil); !slices.Equal(got, base) {
		t.Fatalf("overlay with nothing = %v, want %v", got, base)
	}
}

// fakeShell writes a shell that prints a profile banner, sets a variable
// and runs its -c command, as `shell -i -l -c cmd` does.
func fakeShell(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "shell")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

// readLoginEnv reads what the login shell exports, past anything its
// profile prints first.
func TestReadLoginEnv(t *testing.T) {
	sh := fakeShell(t, `echo "welcome back"; printf 'noise=1\0'; MOCHY_TEST_PROFILE=set; export MOCHY_TEST_PROFILE; exec /bin/sh -c "$4"`)
	env, err := readLoginEnv(t.Context(), sh)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(env, "MOCHY_TEST_PROFILE=set") {
		t.Fatalf("env %v lacks the profile's variable", env)
	}
	if slices.Contains(env, "noise=1") {
		t.Fatalf("env %v holds the banner's output", env)
	}
}

// A shell that fails, prints no environment or is not set is an error, and
// the caller keeps the process's environment.
func TestReadLoginEnvFails(t *testing.T) {
	for name, sh := range map[string]string{
		"exits non-zero": fakeShell(t, "exit 3\n"),
		"prints nothing": fakeShell(t, "exit 0\n"),
		"missing":        filepath.Join(t.TempDir(), "absent"),
		"unset":          "",
	} {
		t.Run(name, func(t *testing.T) {
			if env, err := readLoginEnv(t.Context(), sh); err == nil {
				t.Fatalf("env %v, want an error", env)
			}
		})
	}
}
