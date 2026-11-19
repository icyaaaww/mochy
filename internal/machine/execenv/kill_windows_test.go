//go:build windows

package execenv_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// worldShell runs the world's scripts: the contract's cases are POSIX sh,
// which Git for Windows puts on PATH.
const worldShell = "sh"

// notApplicableOnOS is what a Windows host lacks of a POSIX one.
var notApplicableOnOS = map[string]string{
	"LoginShell": "a POSIX shell on Windows runs a script with -c, not as a login shell: MSYS profiles change to the home directory",
	"Signals":    "Windows has no signals: every stop ends the command's job at once, and a job ended so reads as KILL",
	"FileModes":  "NTFS keeps no Unix mode bits; Go reports 0666 or 0444",
	"Symlinks":   "Git for Windows' ln -s copies the file unless symlinks are enabled for the user",
	"PosixPaths": "Git for Windows' tools print /tmp-style paths; FS takes drive paths",
}

// killRecorded kills every shim recorded in the state directory, as the
// reboot would; its job closing takes the command's tree with it, and the
// shim seals nothing.
func killRecorded(t *testing.T, dir string) {
	metas, _ := filepath.Glob(filepath.Join(dir, "worlds", "*", "procs", "*", "meta.json"))
	for _, p := range metas {
		var m struct {
			Shim int `json:"shim"`
		}
		if b, err := os.ReadFile(p); err != nil || json.Unmarshal(b, &m) != nil || m.Shim <= 0 {
			continue
		}
		shim, err := os.FindProcess(m.Shim)
		if err != nil {
			continue
		}
		if shim.Kill() == nil {
			_, _ = shim.Wait()
		}
		_ = shim.Release()
	}
}
