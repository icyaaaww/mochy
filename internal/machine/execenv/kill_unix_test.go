//go:build darwin || linux

package execenv_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// worldShell runs the world's scripts.
const worldShell = "/bin/sh"

// notApplicableOnOS is what this OS adds to the contract's declarations.
var notApplicableOnOS = map[string]string{}

// killRecorded kills every shim and process group recorded in the state
// directory, as the reboot would; the shim first, so it seals nothing.
func killRecorded(t *testing.T, dir string) {
	metas, _ := filepath.Glob(filepath.Join(dir, "worlds", "*", "procs", "*", "meta.json"))
	for _, p := range metas {
		var m struct {
			PGID int `json:"pgid"`
			Shim int `json:"shim"`
		}
		if b, err := os.ReadFile(p); err == nil && json.Unmarshal(b, &m) == nil && m.PGID > 0 {
			if m.Shim > 0 {
				_ = syscall.Kill(m.Shim, syscall.SIGKILL)
			}
			_ = syscall.Kill(-m.PGID, syscall.SIGKILL)
		}
	}
}
