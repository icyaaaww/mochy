//go:build windows

package hostexec

import "context"

// LoginEnv returns base unchanged on Windows, where GUI and daemon processes
// already inherit the user's environment and scripts do not use login shells.
func LoginEnv(_ context.Context, _ string, base []string) ([]string, error) {
	return base, nil
}
