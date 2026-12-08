//go:build darwin || linux

package hostexec

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// overlayEnv builds the resulting environment from over (excluding shellOwn)
// and restores only the shellOwn entries present in base; variables present in
// base but absent from over (unset by the user's profile) are dropped.
func TestOverlayEnv(t *testing.T) {
	base := []string{"PATH=/usr/bin", "HOME=/h", "HTTP_PROXY=http://old", "PWD=/app"}
	over := []string{"PATH=/opt/homebrew/bin:/usr/bin", "HOME=/h", "PWD=/h", "OLDPWD=/x", "SHLVL=2", "_=/usr/bin/env", "NVM_DIR=/h/.nvm"}
	want := []string{"PATH=/opt/homebrew/bin:/usr/bin", "HOME=/h", "NVM_DIR=/h/.nvm", "PWD=/app"}
	if got := overlayEnv(base, over); !slices.Equal(got, want) {
		t.Fatalf("overlayEnv = %v, want %v", got, want)
	}
	if got := overlayEnv(base, nil); !slices.Equal(got, []string{"PWD=/app"}) {
		t.Fatalf("overlayEnv with empty over = %v, want [PWD=/app]", got)
	}
}

// fakeLoginShell writes a shell that prints a profile banner, sets a variable
// and runs its -c command, as `shell -i -l -c cmd` does.
func fakeLoginShell(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "shell")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

// LoginEnv reads what the login shell exports, past anything its profile
// prints first, and preserves inherited variables the profile keeps.
func TestLoginEnv(t *testing.T) {
	sh := fakeLoginShell(t, `echo "welcome back"; printf 'noise=1\0'; MOCHY_TEST_PROFILE=set; export MOCHY_TEST_PROFILE; exec /bin/sh -c "$4"`)
	base := []string{"PATH=" + os.Getenv("PATH"), "KEEP=1"}
	env, err := LoginEnv(t.Context(), sh, base)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(env, "MOCHY_TEST_PROFILE=set") {
		t.Fatalf("env %v lacks the profile's variable", env)
	}
	if !slices.Contains(env, "KEEP=1") {
		t.Fatalf("env %v lost base variable", env)
	}
	if slices.Contains(env, "noise=1") {
		t.Fatalf("env %v holds the banner's output", env)
	}
}

// A variable explicitly unset by the user's login shell profile is removed from
// the captured environment rather than resurrected from base.
func TestLoginEnvUnsetRemovesInheritedVar(t *testing.T) {
	sh := fakeLoginShell(t, `unset HTTP_PROXY; exec /bin/sh -c "$4"`)
	base := []string{"PATH=" + os.Getenv("PATH"), "HTTP_PROXY=http://stale.invalid:8080", "KEEP=1", "PWD=/app"}
	env, err := LoginEnv(t.Context(), sh, base)
	if err != nil {
		t.Fatal(err)
	}
	for _, kv := range env {
		if kv == "HTTP_PROXY=http://stale.invalid:8080" || len(kv) >= 11 && kv[:11] == "HTTP_PROXY=" {
			t.Fatalf("env %v resurrected unset HTTP_PROXY", env)
		}
	}
	if !slices.Contains(env, "KEEP=1") {
		t.Fatalf("env %v lost kept variable", env)
	}
	if !slices.Contains(env, "PWD=/app") {
		t.Fatalf("env %v lost base PWD", env)
	}
}

// When $SHELL is unset (systemd, launchd, cron), DiscoverShell picks the
// fallback shell (bash) and LoginEnv captures from that exact fallback shell.
func TestDiscoverShellAndLoginEnvWhenShellUnset(t *testing.T) {
	binDir := t.TempDir()
	fakeBash := filepath.Join(binDir, "bash")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = \"-i\" ] && [ \"$2\" = \"-l\" ] && [ \"$3\" = \"-c\" ]; then\n" +
		"  MOCHY_FALLBACK_PROFILE=from-fallback; export MOCHY_FALLBACK_PROFILE\n" +
		"  exec /bin/sh -c \"$4\"\n" +
		"fi\n" +
		"exec /bin/sh \"$@\"\n"
	if err := os.WriteFile(fakeBash, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", "")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	sh := DiscoverShell()
	if sh != fakeBash {
		t.Fatalf("DiscoverShell() = %q, want %q", sh, fakeBash)
	}
	env, err := LoginEnv(t.Context(), sh, os.Environ())
	if err != nil {
		t.Fatalf("LoginEnv(%q): %v", sh, err)
	}
	if !slices.Contains(env, "MOCHY_FALLBACK_PROFILE=from-fallback") {
		t.Fatalf("env lacks fallback shell's exported var: %v", env)
	}
}

// A shell that fails, prints no environment or is not set returns base
// unchanged along with the error.
func TestLoginEnvFails(t *testing.T) {
	base := []string{"PATH=/usr/bin", "KEEP=1"}
	for name, sh := range map[string]string{
		"exits non-zero": fakeLoginShell(t, "exit 3\n"),
		"prints nothing": fakeLoginShell(t, "exit 0\n"),
		"missing":        filepath.Join(t.TempDir(), "absent"),
		"unset":          "",
	} {
		t.Run(name, func(t *testing.T) {
			env, err := LoginEnv(t.Context(), sh, base)
			if err == nil {
				t.Fatalf("env %v, want an error", env)
			}
			if !slices.Equal(env, base) {
				t.Fatalf("fallback env = %v, want %v", env, base)
			}
		})
	}
}
