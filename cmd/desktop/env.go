//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
)

// loginShellTimeout bounds reading the login shell's environment.
const loginShellTimeout = 10 * time.Second

// shellOwn are variables that describe the probing shell process itself,
// not the user's setup.
var shellOwn = []string{"_", "PWD", "OLDPWD", "SHLVL"}

// loginEnv starts reading the environment the user's login shell sets up
// and returns a wait for it. A launch from the dock or the app menu starts
// with the session's bare environment, a PATH without the package managers,
// version managers and directories the user's shell profile adds, so
// commands the agent runs would not find the user's tools. The result is
// this process's environment with the shell's values over it; when the
// shell fails or takes longer than loginShellTimeout, it is this process's
// environment alone, and the log says why.
func loginEnv(ctx context.Context) func() []string {
	ch := make(chan []string, 1)
	go func() {
		over, err := readLoginEnv(ctx, os.Getenv("SHELL"))
		if err != nil {
			fmt.Fprintf(stderr, "desktop: login shell environment: %v; commands get this process's environment\n", err)
		}
		ch <- overlay(os.Environ(), over)
	}()
	return sync.OnceValue(func() []string { return <-ch })
}

// readLoginEnv runs shell as an interactive login shell and returns the
// environment it prints. Profiles may print anything first, so the
// environment is read after a random marker.
func readLoginEnv(ctx context.Context, shell string) ([]string, error) {
	if shell == "" {
		return nil, fmt.Errorf("SHELL is not set")
	}
	ctx, cancel := context.WithTimeout(ctx, loginShellTimeout)
	defer cancel()
	marker := rand.Text()
	cmd := exec.CommandContext(ctx, shell, "-i", "-l", "-c", "printf '%s' "+marker+"; env -0")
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

// overlay is base with over's variables set on it, except shellOwn; a
// variable keeps its place in base, new ones follow in over's order.
func overlay(base, over []string) []string {
	out := append([]string(nil), base...)
	at := map[string]int{}
	for i, kv := range out {
		k, _, _ := strings.Cut(kv, "=")
		at[k] = i
	}
	for _, kv := range over {
		k, _, _ := strings.Cut(kv, "=")
		if slices.Contains(shellOwn, k) {
			continue
		}
		if i, ok := at[k]; ok {
			out[i] = kv
			continue
		}
		at[k] = len(out)
		out = append(out, kv)
	}
	return out
}
