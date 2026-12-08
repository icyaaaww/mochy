//go:build darwin || linux

package hostexec

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// loginShellTimeout bounds capturing the user's login shell environment once at
// host startup.
const loginShellTimeout = 10 * time.Second

// shellOwn are variables that describe the probing shell process itself, not
// the user's setup.
var shellOwn = []string{"_", "PWD", "OLDPWD", "SHLVL"}

// LoginEnv runs shell once as an interactive login shell and returns its
// exported environment, dropping shellOwn and restoring only shellOwn entries
// present in base (so variables unset by the user's profile stay unset).
// Callers capture this once at startup and pass it as Config.Env so
// per-command scripts can run in a fast non-login `shell -c`. On failure,
// LoginEnv returns base unchanged along with the error so the caller can log
// it and continue.
func LoginEnv(ctx context.Context, shell string, base []string) ([]string, error) {
	over, err := readLoginEnv(ctx, shell, base)
	if err != nil {
		return base, err
	}
	return overlayEnv(base, over), nil
}

// readLoginEnv runs shell as an interactive login shell and returns the
// environment it prints. Profiles may print anything first, so the
// environment is read after a random marker.
func readLoginEnv(ctx context.Context, shell string, base []string) ([]string, error) {
	if shell == "" {
		return nil, fmt.Errorf("SHELL is not set")
	}
	ctx, cancel := context.WithTimeout(ctx, loginShellTimeout)
	defer cancel()
	marker := rand.Text()
	cmd := exec.CommandContext(ctx, shell, "-i", "-l", "-c", "printf '%s' "+marker+"; env -0")
	if base != nil {
		cmd.Env = base
	}
	detach(cmd) // a profile must not grab this process's terminal
	// A daemon the profile starts can keep the output open after the shell
	// exits.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", shell, err)
	}
	i := bytes.Index(out, []byte(marker))
	if i < 0 {
		return nil, fmt.Errorf("%s printed no environment", shell)
	}
	var env []string
	for kv := range strings.SplitSeq(string(out[i+len(marker):]), "\x00") {
		if k, _, ok := strings.Cut(kv, "="); ok && k != "" {
			env = append(env, kv)
		}
	}
	return env, nil
}

// overlayEnv returns over without the probing shell's own variables (shellOwn),
// restoring only those shellOwn entries that were present in base. Variables
// unset in the login profile (present in base, absent from over) are dropped.
func overlayEnv(base, over []string) []string {
	out := make([]string, 0, len(over)+len(shellOwn))
	for _, kv := range over {
		k, _, _ := strings.Cut(kv, "=")
		if slices.Contains(shellOwn, k) {
			continue
		}
		out = append(out, kv)
	}
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if slices.Contains(shellOwn, k) {
			out = append(out, kv)
		}
	}
	return out
}
