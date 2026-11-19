//go:build darwin || linux

package main

import (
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
